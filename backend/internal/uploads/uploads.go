package uploads

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/tus/tusd/v2/pkg/filelocker"
	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
)

const BasePath = "/api/uploads/"

type Limits struct {
	MaxFileSize     int64 `json:"maxFileSize"`
	MaxDropSize     int64 `json:"maxDropSize"`
	MaxFilesPerDrop int   `json:"maxFilesPerDrop"`
	ChunkSize       int64 `json:"chunkSize"`
}

type Service struct {
	db           *sql.DB
	directory    string
	limits       Limits
	abandonedAge time.Duration
	store        filestore.FileStore
	locker       filelocker.FileLocker
	handler      http.Handler
	createMu     sync.Mutex
}

func New(db *sql.DB, directory string, limits Limits, abandonedAge time.Duration) (*Service, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create upload directory: %w", err)
	}

	store := filestore.New(directory)
	store.DirModePerm = 0o700
	store.FileModePerm = 0o600
	locker := filelocker.New(directory)
	composer := tusd.NewStoreComposer()
	store.UseIn(composer)
	locker.UseIn(composer)

	service := &Service{
		db:           db,
		directory:    directory,
		limits:       limits,
		abandonedAge: abandonedAge,
		store:        store,
		locker:       locker,
	}

	handler, err := tusd.NewHandler(tusd.Config{
		BasePath:                  BasePath,
		StoreComposer:             composer,
		MaxSize:                   limits.MaxFileSize,
		DisableDownload:           true,
		DisableConcatenation:      true,
		PreUploadCreateCallback:   service.beforeCreate,
		PreFinishResponseCallback: service.beforeFinish,
		RespectForwardedHeaders:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("create upload handler: %w", err)
	}
	service.handler = http.StripPrefix(BasePath, handler)
	return service, nil
}

func (service *Service) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost && request.Method != http.MethodOptions {
		id := strings.Trim(strings.TrimPrefix(request.URL.Path, BasePath), "/")
		if id == "" || strings.Contains(id, "/") || !service.ownsUpload(request.Context(), id) {
			http.NotFound(response, request)
			return
		}
	}
	service.handler.ServeHTTP(response, request)
}

func (service *Service) ConfigHandler(response http.ResponseWriter, _ *http.Request) {
	response.Header().Set("Content-Type", "application/json")
	response.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(response).Encode(service.limits)
}

func (service *Service) beforeCreate(hook tusd.HookEvent) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
	user, ok := auth.UserFromContext(hook.Context)
	if !ok {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("unauthorized", "authentication required", http.StatusUnauthorized)
	}

	filename := safeFilename(hook.Upload.MetaData["filename"])
	batchID := hook.Upload.MetaData["batchId"]
	if filename == "" || len(filename) > 255 || batchID == "" || len(batchID) > 100 {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("invalid_metadata", "filename and batchId metadata are required", http.StatusBadRequest)
	}

	service.createMu.Lock()
	defer service.createMu.Unlock()
	count, size, err := service.batchUsage(hook.Context, user.ID, batchID)
	if err != nil {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("upload_storage_error", "could not validate upload limits", http.StatusInternalServerError)
	}
	if count+1 > service.limits.MaxFilesPerDrop || size+hook.Upload.Size > service.limits.MaxDropSize {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("drop_limit_exceeded", "upload exceeds drop limits", http.StatusRequestEntityTooLarge)
	}

	metadata := hook.Upload.MetaData
	metadata["filename"] = filename
	metadata["ownerId"] = strconv.FormatInt(user.ID, 10)
	return tusd.HTTPResponse{}, tusd.FileInfoChanges{MetaData: metadata}, nil
}

func (service *Service) beforeFinish(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	ownerID, err := strconv.ParseInt(hook.Upload.MetaData["ownerId"], 10, 64)
	if err != nil {
		return tusd.HTTPResponse{}, tusd.NewError("invalid_owner", "upload owner is invalid", http.StatusInternalServerError)
	}
	contentType := hook.Upload.MetaData["filetype"]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_, err = service.db.ExecContext(hook.Context, `
		INSERT INTO files (id, owner_id, storage_key, original_name, content_type, size_bytes)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING
	`, hook.Upload.ID, ownerID, hook.Upload.ID, hook.Upload.MetaData["filename"], contentType, hook.Upload.Size)
	if err != nil {
		return tusd.HTTPResponse{}, tusd.NewError("metadata_storage_error", "could not save completed upload", http.StatusInternalServerError)
	}
	return tusd.HTTPResponse{}, nil
}

func (service *Service) ownsUpload(ctx context.Context, id string) bool {
	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return false
	}
	upload, err := service.store.GetUpload(ctx, id)
	if err != nil {
		return false
	}
	info, err := upload.GetInfo(ctx)
	return err == nil && info.MetaData["ownerId"] == strconv.FormatInt(user.ID, 10)
}

func (service *Service) batchUsage(ctx context.Context, ownerID int64, batchID string) (int, int64, error) {
	entries, err := filepath.Glob(filepath.Join(service.directory, "*.info"))
	if err != nil {
		return 0, 0, err
	}
	owner := strconv.FormatInt(ownerID, 10)
	var count int
	var size int64
	for _, entry := range entries {
		id := strings.TrimSuffix(filepath.Base(entry), ".info")
		upload, err := service.store.GetUpload(ctx, id)
		if err != nil {
			continue
		}
		info, err := upload.GetInfo(ctx)
		if err == nil && info.MetaData["ownerId"] == owner && info.MetaData["batchId"] == batchID {
			count++
			size += info.Size
		}
	}
	return count, size, nil
}

func (service *Service) CleanupAbandoned(ctx context.Context) error {
	entries, err := filepath.Glob(filepath.Join(service.directory, "*.info"))
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-service.abandonedAge)
	for _, entry := range entries {
		stat, err := os.Stat(entry)
		if err != nil || stat.ModTime().After(cutoff) {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(entry), ".info")
		upload, err := service.store.GetUpload(ctx, id)
		if err != nil {
			continue
		}
		info, err := upload.GetInfo(ctx)
		if err != nil || info.Offset >= info.Size {
			continue
		}
		lock, err := service.locker.NewLock(id)
		if err != nil || lock.Lock(ctx, func() {}) != nil {
			continue
		}
		_ = os.Remove(filepath.Join(service.directory, id))
		_ = os.Remove(entry)
		_ = lock.Unlock()
	}
	return nil
}

func safeFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	if name == "." || name == "/" {
		return ""
	}
	return name
}
