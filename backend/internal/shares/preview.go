package shares

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
)

// GetOwnerFile resolves the dashboard's expected-file ID to completed storage.
// Owners can inspect revoked and expired shares without reactivating their links.
func (service *Service) GetOwnerFile(ctx context.Context, ownerID int64, shareID, fileID string) (PublicDownload, error) {
	var file PublicDownload
	err := service.db.QueryRowContext(ctx, `
		SELECT files.id, files.storage_key, files.original_name, files.content_type, files.size_bytes
		FROM files
		JOIN shares ON shares.id = files.share_id
		LEFT JOIN share_expected_files expected ON expected.completed_file_id = files.id
		WHERE shares.id = ? AND shares.owner_id = ? AND files.owner_id = ?
		  AND shares.deleted_at IS NULL AND shares.status != ?
		  AND (expected.id = ? OR (expected.id IS NULL AND files.id = ?))
	`, shareID, ownerID, ownerID, StatusCleanupPending, fileID, fileID).Scan(
		&file.ID, &file.StorageKey, &file.Name, &file.ContentType, &file.SizeBytes,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicDownload{}, ErrNotFound
	}
	if err != nil {
		return PublicDownload{}, fmt.Errorf("get owner file: %w", err)
	}
	return file, nil
}

func (handler *Handler) ownerFile(response http.ResponseWriter, request *http.Request) {
	setPublicHeaders(response)
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/api/shares/"), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] != "files" || parts[2] == "" {
		http.NotFound(response, request)
		return
	}
	file, err := handler.service.GetOwnerFile(request.Context(), user.ID, parts[0], parts[2])
	if errors.Is(err, ErrNotFound) {
		http.NotFound(response, request)
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not load file")
		return
	}
	handler.serveFile(response, request, file)
}

// Inspect bytes rather than trusting uploader-provided MIME types or filenames.
// In particular, HTML and SVG must never execute on the application's origin.
func previewContentType(file *os.File) (string, error) {
	var header [512]byte
	n, err := file.ReadAt(header[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	contentType := http.DetectContentType(header[:n])
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp",
		"video/mp4", "video/webm", "audio/mpeg", "audio/ogg", "application/ogg", "audio/wave", "audio/aiff", "application/pdf":
		return contentType, nil
	default:
		return "", errors.New("unsupported preview format")
	}
}
