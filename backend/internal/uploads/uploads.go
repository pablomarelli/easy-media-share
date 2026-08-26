package uploads

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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
	// A create has no tus lock yet, so cleanup cannot sweep between reservation and file creation.
	cleanupBarrier chan struct{}
}

type creationReservation struct {
	shareID        string
	expectedFileID string
	attemptID      string
	uploadID       string
	reserved       bool
}

type creationReservationKey struct{}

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
		directory:      directory,
		limits:         limits,
		abandonedAge:   abandonedAge,
		shares:         shareService,
		store:          store,
		locker:         locker,
		cleanupBarrier: make(chan struct{}, 1),
	}
	service.cleanupBarrier <- struct{}{}

	handler, err := tusd.NewHandler(tusd.Config{
		BasePath:                   BasePath,
		StoreComposer:              composer,
		MaxSize:                    limits.MaxFileSize,
		DisableDownload:            true,
		DisableConcatenation:       true,
		PreUploadCreateCallback:    service.beforeCreate,
		PreUploadTerminateCallback: service.beforeTerminate,
		PreFinishResponseCallback:  service.beforeFinish,
		RespectForwardedHeaders:    true,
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
		touchActivity := request.Method == http.MethodHead || request.Method == http.MethodPatch || request.Method == http.MethodDelete
		if id == "" || strings.Contains(id, "/") || !service.ownsUpload(request.Context(), id, touchActivity) {
			http.NotFound(response, request)
			return
		}
		if request.Method == http.MethodDelete {
			upload, err := service.store.GetUpload(request.Context(), id)
			if err == nil {
				info, infoErr := upload.GetInfo(request.Context())
				if infoErr == nil {
					terminated = &info
				}
			}
		}
	}
	if request.Method == http.MethodPost {
		if err := service.acquireCleanupBarrier(request.Context()); err != nil {
			http.Error(response, "request canceled", http.StatusRequestTimeout)
			return
		}
		defer service.releaseCleanupBarrier()
		reservation := &creationReservation{}
		request = request.WithContext(context.WithValue(request.Context(), creationReservationKey{}, reservation))
		tracked := &statusWriter{ResponseWriter: response, status: http.StatusOK}
		service.handler.ServeHTTP(tracked, request)
		if tracked.status != http.StatusCreated && reservation.reserved {
			if _, err := service.store.GetUpload(request.Context(), reservation.uploadID); err != nil {
				if err := service.shares.ReleaseUpload(request.Context(), reservation.shareID, reservation.expectedFileID, reservation.attemptID); err != nil {
					slog.Error("release failed upload creation reservation", "error", err)
				}
			}
		}
		return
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
	uploadID := uploadIDFor(attemptID)
	if reservation, ok := hook.Context.Value(creationReservationKey{}).(*creationReservation); ok {
		reservation.shareID = shareID
		reservation.expectedFileID = expectedFileID
		reservation.attemptID = attemptID
		reservation.uploadID = uploadID
		reservation.reserved = true
	}

	metadata := hook.Upload.MetaData
	metadata["filename"] = filename
	metadata["ownerId"] = strconv.FormatInt(user.ID, 10)
	return tusd.HTTPResponse{}, tusd.FileInfoChanges{ID: uploadID, MetaData: metadata}, nil
}

func (service *Service) beforeTerminate(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	if hook.Upload.Offset >= hook.Upload.Size {
		return tusd.HTTPResponse{}, tusd.NewError("completed_upload", "completed uploads cannot be terminated", http.StatusConflict)
	}
	return tusd.HTTPResponse{}, nil
}

func (service *Service) beforeFinish(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	if err := service.completeStoredUpload(hook.Context, hook.Upload); err != nil {
		return tusd.HTTPResponse{}, tusd.NewError("metadata_storage_error", "could not save completed upload", http.StatusInternalServerError)
	}
	return tusd.HTTPResponse{}, nil
}

func (service *Service) completeStoredUpload(ctx context.Context, info tusd.FileInfo) error {
	ownerID, err := strconv.ParseInt(info.MetaData["ownerId"], 10, 64)
	if err != nil {
		return fmt.Errorf("parse upload owner: %w", err)
	}
	contentType := info.MetaData["filetype"]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return service.shares.CompleteUpload(ctx, ownerID, info.MetaData["shareId"], info.MetaData["expectedFileId"], shares.CompletedFile{
		ID:          info.ID,
		AttemptID:   info.MetaData["uploadAttemptId"],
		StorageKey:  info.ID,
		Name:        info.MetaData["filename"],
		ContentType: contentType,
		SizeBytes:   info.Size,
	})
}

func (service *Service) ownsUpload(ctx context.Context, id string, touchActivity bool) bool {
	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return false
	}
	upload, err := service.store.GetUpload(ctx, id)
	if err != nil {
		return false
	}
	info, err := upload.GetInfo(ctx)
	if err != nil || info.MetaData["ownerId"] != strconv.FormatInt(user.ID, 10) {
		return false
	}
	if touchActivity {
		return service.shares.TouchUploadActivity(
			ctx, user.ID, info.MetaData["shareId"], info.MetaData["expectedFileId"], info.MetaData["uploadAttemptId"],
		) == nil
	}
	return service.shares.UploadAvailable(
		ctx, user.ID, info.MetaData["shareId"], info.MetaData["expectedFileId"], info.MetaData["uploadAttemptId"],
	)
}

func (service *Service) CleanupShares(ctx context.Context) error {
	if _, err := service.shares.QueueAbandonedPending(ctx, service.abandonedAge); err != nil {
		return err
	}
	if _, err := service.shares.QueueExpired(ctx, shares.ExpirationGracePeriod); err != nil {
		return err
	}
	now := time.Now()
	jobs, err := service.shares.DueCleanupJobs(ctx, now)
	if err != nil {
		return err
	}
	var cleanupErrors []error
	for _, job := range jobs {
		err := service.cleanupShare(ctx, job)
		if err == nil {
			continue
		}
		if deferErr := service.shares.DeferCleanup(ctx, job.ShareID, job.Attempts, err, now); deferErr != nil {
			err = errors.Join(err, deferErr)
		}
		cleanupErrors = append(cleanupErrors, err)
	}
	return errors.Join(cleanupErrors...)
}

func (service *Service) cleanupShare(ctx context.Context, job shares.CleanupJob) error {
	if err := service.acquireCleanupBarrier(ctx); err != nil {
		return err
	}
	defer service.releaseCleanupBarrier()
	var cleanupErrors []error
	ids := make(map[string]struct{}, len(job.StorageKeys)+len(job.AttemptIDs))
	for _, storageKey := range job.StorageKeys {
		ids[storageKey] = struct{}{}
	}
	for _, attemptID := range job.AttemptIDs {
		ids[uploadIDFor(attemptID)] = struct{}{}
	}
	for id := range ids {
		if err := service.removeUploadArtifacts(ctx, id); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("clean share %s upload %s: %w", job.ShareID, id, err))
		}
	}
	if err := errors.Join(cleanupErrors...); err != nil {
		return err
	}
	if err := service.shares.FinalizeCleanup(ctx, job.ShareID); err != nil && !errors.Is(err, shares.ErrNotFound) {
		return fmt.Errorf("finalize share %s cleanup: %w", job.ShareID, err)
	}
	return nil
}

func (service *Service) acquireCleanupBarrier(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-service.cleanupBarrier:
		return nil
	}
}

func (service *Service) releaseCleanupBarrier() {
	service.cleanupBarrier <- struct{}{}
}

func (service *Service) removeUploadArtifacts(ctx context.Context, id string) error {
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id || strings.ContainsAny(id, `/\`) {
		return errors.New("invalid upload storage key")
	}
	lock, err := service.locker.NewLock(id)
	if err != nil {
		return err
	}
	if err := lock.Lock(ctx, func() {}); err != nil {
		return err
	}
	for _, path := range []string{
		filepath.Join(service.directory, id),
		filepath.Join(service.directory, id+".info"),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.Join(err, lock.Unlock())
		}
	}
	return lock.Unlock()
}

func (service *Service) CleanupAbandoned(ctx context.Context) error {
	entries, err := filepath.Glob(filepath.Join(service.directory, "*.info"))
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-service.abandonedAge)
	presentAttempts := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		id := strings.TrimSuffix(filepath.Base(entry), ".info")
		if upload, err := service.store.GetUpload(ctx, id); err == nil {
			if info, err := upload.GetInfo(ctx); err == nil && info.MetaData["uploadAttemptId"] != "" {
				presentAttempts[info.MetaData["uploadAttemptId"]] = struct{}{}
			}
		}
		lock, err := service.locker.NewLock(id)
		if err != nil || lock.Lock(ctx, func() {}) != nil {
			continue
		}
		upload, err := service.store.GetUpload(ctx, id)
		var info tusd.FileInfo
		if err == nil {
			info, err = upload.GetInfo(ctx)
		}
		if err != nil {
			_ = lock.Unlock()
			continue
		}
		attemptID := info.MetaData["uploadAttemptId"]
		if attemptID != "" {
			presentAttempts[attemptID] = struct{}{}
		}
		shareID := info.MetaData["shareId"]
		if shareID != "" {
			ownerID, ownerErr := strconv.ParseInt(info.MetaData["ownerId"], 10, 64)
			if ownerErr != nil || !service.shares.UploadAvailable(ctx, ownerID, shareID, info.MetaData["expectedFileId"], attemptID) {
				_ = lock.Unlock()
				continue
			}
			if info.Offset >= info.Size {
				err = service.completeStoredUpload(ctx, info)
				_ = lock.Unlock()
				if err != nil {
					return fmt.Errorf("reconcile completed upload %s: %w", id, err)
				}
				continue
			}
			// Live manifest uploads are removed only by the atomic share inactivity transition.
			_ = lock.Unlock()
			continue
		}
		if info.Offset >= info.Size {
			_ = lock.Unlock()
			continue
		}
		stat, err := os.Stat(filepath.Join(service.directory, id))
		if err != nil || stat.ModTime().After(cutoff) {
			_ = lock.Unlock()
			continue
		}
		terminatable, ok := upload.(tusd.TerminatableUpload)
		if !ok {
			_ = lock.Unlock()
			return fmt.Errorf("upload %s cannot be terminated", id)
		}
		err = terminatable.Terminate(ctx)
		_ = lock.Unlock()
		if err != nil {
			return fmt.Errorf("terminate abandoned upload %s: %w", id, err)
		}
		delete(presentAttempts, attemptID)
		if err := service.shares.ReleaseUpload(ctx, info.MetaData["shareId"], info.MetaData["expectedFileId"], attemptID); err != nil {
			slog.Error("release abandoned upload reservation", "upload", id, "error", err)
		}
	}
	return service.shares.ReleaseOrphanedUploads(ctx, cutoff, presentAttempts)
}

func uploadIDFor(attemptID string) string {
	id := sha256.Sum256([]byte(attemptID))
	return base64.RawURLEncoding.EncodeToString(id[:])
}

func safeFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	return name
}
