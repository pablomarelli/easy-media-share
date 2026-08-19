package uploads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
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
	directory    string
	limits       Limits
	abandonedAge time.Duration
	shares       *shares.Service
	store        filestore.FileStore
	locker       filelocker.FileLocker
	handler      http.Handler
}

func New(directory string, limits Limits, abandonedAge time.Duration, shareService *shares.Service) (*Service, error) {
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
		directory:    directory,
		limits:       limits,
		abandonedAge: abandonedAge,
		shares:       shareService,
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
	var terminated *tusd.FileInfo
	if request.Method != http.MethodPost && request.Method != http.MethodOptions {
		id := strings.Trim(strings.TrimPrefix(request.URL.Path, BasePath), "/")
		if id == "" || strings.Contains(id, "/") || !service.ownsUpload(request.Context(), id) {
			http.NotFound(response, request)
			return
		}
		if request.Method == http.MethodDelete {
			upload, err := service.store.GetUpload(request.Context(), id)
			if err == nil {
				info, infoErr := upload.GetInfo(request.Context())
				if infoErr == nil {
					if info.Offset >= info.Size {
						http.Error(response, "completed uploads cannot be terminated", http.StatusConflict)
						return
					}
					terminated = &info
				}
			}
		}
	}
	if terminated != nil {
		tracked := &statusWriter{ResponseWriter: response, status: http.StatusOK}
		service.handler.ServeHTTP(tracked, request)
		if tracked.status == http.StatusNoContent {
			if err := service.shares.ReleaseUpload(request.Context(), terminated.MetaData["shareId"], terminated.MetaData["expectedFileId"], terminated.MetaData["uploadAttemptId"]); err != nil {
				slog.Error("release terminated upload reservation", "upload", terminated.ID, "error", err)
			}
		}
		return
	}
	service.handler.ServeHTTP(response, request)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (writer *statusWriter) WriteHeader(status int) {
	writer.status = status
	writer.ResponseWriter.WriteHeader(status)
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
	shareID := hook.Upload.MetaData["shareId"]
	expectedFileID := hook.Upload.MetaData["expectedFileId"]
	attemptID := hook.Upload.MetaData["uploadAttemptId"]
	if filename == "" || len(filename) > 255 || shareID == "" || expectedFileID == "" || attemptID == "" {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("invalid_metadata", "filename, shareId, expectedFileId, and uploadAttemptId metadata are required", http.StatusBadRequest)
	}
	if err := service.shares.ReserveUpload(hook.Context, user.ID, shareID, expectedFileID, attemptID, filename, hook.Upload.MetaData["filetype"], hook.Upload.Size); err != nil {
		switch {
		case errors.Is(err, shares.ErrNotFound):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("upload_not_found", "expected upload not found", http.StatusNotFound)
		case errors.Is(err, shares.ErrConflict):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("upload_conflict", "expected upload is already complete", http.StatusConflict)
		case errors.Is(err, shares.ErrInvalid):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("invalid_upload", "upload does not match the expected file", http.StatusBadRequest)
		default:
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("upload_storage_error", "could not validate upload", http.StatusInternalServerError)
		}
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
	err = service.shares.CompleteUpload(hook.Context, ownerID, hook.Upload.MetaData["shareId"], hook.Upload.MetaData["expectedFileId"], shares.CompletedFile{
		ID:          hook.Upload.ID,
		AttemptID:   hook.Upload.MetaData["uploadAttemptId"],
		StorageKey:  hook.Upload.ID,
		Name:        hook.Upload.MetaData["filename"],
		ContentType: contentType,
		SizeBytes:   hook.Upload.Size,
	})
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
		upload, err = service.store.GetUpload(ctx, id)
		if err == nil {
			info, err = upload.GetInfo(ctx)
		}
		if err != nil || info.Offset >= info.Size {
			_ = lock.Unlock()
			continue
		}
		_ = service.shares.ReleaseUpload(ctx, info.MetaData["shareId"], info.MetaData["expectedFileId"], info.MetaData["uploadAttemptId"])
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
