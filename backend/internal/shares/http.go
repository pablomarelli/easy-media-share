package shares

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/clientip"
)

type Handler struct {
	service          *Service
	uploadDirectory  string
	downloads        *downloadLimiter
	thumbnailSlots   chan struct{}
	clientIPResolver func(*http.Request) string
}

type HandlerOption func(*Handler)

func WithDownloadConcurrency(fileLimit, zipLimit int) HandlerOption {
	return func(handler *Handler) {
		handler.downloads = newDownloadLimiter(fileLimit, zipLimit)
	}
}

func WithClientIPResolver(resolver func(*http.Request) string) HandlerOption {
	return func(handler *Handler) {
		handler.clientIPResolver = resolver
	}
}

func NewHandler(service *Service, uploadDirectory string, options ...HandlerOption) *Handler {
	directClients := clientip.New(nil)
	handler := &Handler{
		service:          service,
		uploadDirectory:  uploadDirectory,
		downloads:        newDownloadLimiter(4, 1),
		thumbnailSlots:   make(chan struct{}, 2),
		clientIPResolver: directClients.ClientIP,
	}
	for _, option := range options {
		option(handler)
	}
	return handler
}

func (handler *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if strings.HasPrefix(request.URL.Path, "/api/public/shares/") {
		setPublicHeaders(response)
	}
	switch {
	case request.Method == http.MethodPost && request.URL.Path == "/api/shares":
		handler.create(response, request)
	case request.Method == http.MethodGet && request.URL.Path == "/api/shares":
		handler.listOwner(response, request)
	case (request.Method == http.MethodGet || request.Method == http.MethodHead) && strings.HasPrefix(request.URL.Path, "/api/shares/") && strings.Contains(strings.TrimPrefix(request.URL.Path, "/api/shares/"), "/files/"):
		handler.ownerFile(response, request)
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/shares/"):
		handler.owner(response, request)
	case request.Method == http.MethodPatch && strings.HasPrefix(request.URL.Path, "/api/shares/"):
		handler.updateOwner(response, request)
	case request.Method == http.MethodDelete && strings.HasPrefix(request.URL.Path, "/api/shares/"):
		handler.deleteOwner(response, request)
	case request.Method == http.MethodPost && strings.HasPrefix(request.URL.Path, "/api/shares/") && strings.HasSuffix(request.URL.Path, "/rotate-token"):
		handler.rotateOwnerToken(response, request)
	case request.Method == http.MethodPut && strings.HasPrefix(request.URL.Path, "/api/shares/") && strings.HasSuffix(request.URL.Path, "/access"):
		handler.setOwnerAccess(response, request)
	case (request.Method == http.MethodGet || request.Method == http.MethodHead) && strings.HasPrefix(request.URL.Path, "/api/public/shares/"):
		handler.public(response, request)
	default:
		http.NotFound(response, request)
	}
}

func (handler *Handler) deleteOwner(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id := strings.TrimPrefix(request.URL.Path, "/api/shares/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(response, request)
		return
	}
	cleanup, err := handler.service.QueueOwnerCleanup(request.Context(), user.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(response, request)
	case err != nil:
		writeError(response, http.StatusInternalServerError, "could not delete share")
	default:
		writeJSON(response, http.StatusAccepted, cleanup)
	}
}

func (handler *Handler) listOwner(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	ownerShares, err := handler.service.ListOwner(request.Context(), user.ID, request.URL.Query().Get("status"))
	if errors.Is(err, ErrInvalid) {
		writeError(response, http.StatusBadRequest, "invalid status filter")
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not list shares")
		return
	}
	writeJSON(response, http.StatusOK, ownerShares)
}

func (handler *Handler) create(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	var input struct {
		Files []FileInput `json:"files"`
	}
	decoder := json.NewDecoder(io.LimitReader(request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(response, http.StatusBadRequest, "invalid share manifest")
		return
	}
	share, err := handler.service.Create(request.Context(), user.ID, input.Files)
	if errors.Is(err, ErrInvalid) {
		writeError(response, http.StatusBadRequest, "invalid share manifest")
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not create share")
		return
	}
	writeJSON(response, http.StatusCreated, share)
}

func (handler *Handler) owner(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id := strings.TrimPrefix(request.URL.Path, "/api/shares/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(response, request)
		return
	}
	share, err := handler.service.GetOwner(request.Context(), user.ID, id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(response, request)
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not load share")
		return
	}
	writeJSON(response, http.StatusOK, share)
}

func (handler *Handler) updateOwner(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id := strings.TrimPrefix(request.URL.Path, "/api/shares/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(response, request)
		return
	}
	update, err := decodeShareUpdate(request)
	if err != nil {
		writeError(response, http.StatusBadRequest, "invalid share update")
		return
	}
	share, err := handler.service.UpdateOwner(request.Context(), user.ID, id, update)
	switch {
	case errors.Is(err, ErrInvalid):
		writeError(response, http.StatusBadRequest, "invalid share update")
	case errors.Is(err, ErrNotFound):
		http.NotFound(response, request)
	case errors.Is(err, ErrConflict):
		writeError(response, http.StatusConflict, "share can no longer be restored")
	case err != nil:
		writeError(response, http.StatusInternalServerError, "could not update share")
	default:
		writeJSON(response, http.StatusOK, share)
	}
}

func (handler *Handler) rotateOwnerToken(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id, ok := ownerActionID(request.URL.Path, "rotate-token")
	if !ok {
		http.NotFound(response, request)
		return
	}
	share, err := handler.service.RotateOwnerToken(request.Context(), user.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(response, request)
	case errors.Is(err, ErrConflict):
		writeError(response, http.StatusConflict, "only active shares can rotate links")
	case err != nil:
		writeError(response, http.StatusInternalServerError, "could not rotate share link")
	default:
		writeJSON(response, http.StatusOK, share)
	}
}

func (handler *Handler) setOwnerAccess(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id, ok := ownerActionID(request.URL.Path, "access")
	if !ok {
		http.NotFound(response, request)
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	decoder := json.NewDecoder(io.LimitReader(request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(response, http.StatusBadRequest, "invalid share access")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(response, http.StatusBadRequest, "invalid share access")
		return
	}
	access, err := handler.service.SetOwnerAccess(request.Context(), user.ID, id, input.Status)
	switch {
	case errors.Is(err, ErrInvalid):
		writeError(response, http.StatusBadRequest, "invalid share access")
	case errors.Is(err, ErrNotFound):
		http.NotFound(response, request)
	case errors.Is(err, ErrConflict):
		writeError(response, http.StatusConflict, "share access cannot be changed")
	case err != nil:
		writeError(response, http.StatusInternalServerError, "could not change share access")
	default:
		writeJSON(response, http.StatusOK, access)
	}
}

func ownerActionID(path, action string) (string, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/api/shares/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != action {
		return "", false
	}
	return parts[0], true
}

func decodeShareUpdate(request *http.Request) (ShareUpdate, error) {
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(io.LimitReader(request.Body, 1<<20))
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		return ShareUpdate{}, ErrInvalid
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ShareUpdate{}, ErrInvalid
	}
	var update ShareUpdate
	for name, raw := range fields {
		switch name {
		case "title":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return ShareUpdate{}, ErrInvalid
			}
			var title string
			if err := json.Unmarshal(raw, &title); err != nil {
				return ShareUpdate{}, ErrInvalid
			}
			update.Title = &title
		case "message":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return ShareUpdate{}, ErrInvalid
			}
			var message string
			if err := json.Unmarshal(raw, &message); err != nil {
				return ShareUpdate{}, ErrInvalid
			}
			update.Message = &message
		case "expiresAt":
			update.ExpiresAt.Set = true
			if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				var expiresAt int64
				if err := json.Unmarshal(raw, &expiresAt); err != nil {
					return ShareUpdate{}, ErrInvalid
				}
				update.ExpiresAt.Value = &expiresAt
			}
		default:
			return ShareUpdate{}, ErrInvalid
		}
	}
	return update, nil
}

func (handler *Handler) public(response http.ResponseWriter, request *http.Request) {
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/api/public/shares/"), "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] == "download" {
		handler.downloadAll(response, request, parts[0])
		return
	}
	if len(parts) == 3 && parts[0] != "" && parts[1] == "files" && parts[2] != "" {
		handler.download(response, request, parts[0], parts[2])
		return
	}
	if len(parts) != 1 || parts[0] == "" {
		http.NotFound(response, request)
		return
	}
	share, err := handler.service.GetPublic(request.Context(), parts[0])
	if errors.Is(err, ErrNotFound) {
		http.NotFound(response, request)
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not load share")
		return
	}
	writeJSON(response, http.StatusOK, share)
}

func (handler *Handler) download(response http.ResponseWriter, request *http.Request, token, fileID string) {
	file, err := handler.service.GetPublicFile(request.Context(), token, fileID)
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

func (handler *Handler) serveFile(response http.ResponseWriter, request *http.Request, file PublicDownload) {
	release := handler.acquireDownload(response, request, downloadFile)
	if release == nil {
		return
	}
	defer release()
	stored, err := handler.openPublicFile(file)
	if err != nil {
		slog.Error("open public file", "file_id", file.ID, "error", err)
		http.NotFound(response, request)
		return
	}
	defer stored.Close()
	if request.URL.Query().Get("thumbnail") == "1" {
		handler.thumbnail(response, request, stored)
		return
	}
	name := safeDownloadName(file.Name)
	dispositionType := "attachment"
	contentType := "application/octet-stream"
	if request.URL.Query().Get("preview") == "1" {
		contentType, err = previewContentType(stored)
		if err != nil {
			writeError(response, http.StatusUnsupportedMediaType, "preview unavailable; download this file instead")
			return
		}
		dispositionType = "inline"
		response.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'self'")
		response.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	}
	disposition := mime.FormatMediaType(dispositionType, map[string]string{"filename": name})
	if disposition == "" {
		disposition = "attachment; filename=download"
	}
	response.Header().Set("Content-Disposition", disposition)
	response.Header().Set("Content-Type", contentType)
	http.ServeContent(publicResponseWriter{ResponseWriter: response}, request, name, time.Time{}, stored)
}

func (handler *Handler) downloadAll(response http.ResponseWriter, request *http.Request, token string) {
	files, err := handler.service.GetPublicDownloads(request.Context(), token)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(response, request)
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not load files")
		return
	}
	if request.Method == http.MethodHead {
		response.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "shared-files.zip"}))
		response.Header().Set("Content-Type", "application/zip")
		response.WriteHeader(http.StatusOK)
		return
	}
	release := handler.acquireDownload(response, request, downloadZIP)
	if release == nil {
		return
	}
	defer release()
	storedFiles := make([]*os.File, 0, len(files))
	for _, file := range files {
		stored, err := handler.openPublicFile(file)
		if err != nil {
			for _, opened := range storedFiles {
				_ = opened.Close()
			}
			slog.Error("open public ZIP file", "file_id", file.ID, "error", err)
			http.NotFound(response, request)
			return
		}
		storedFiles = append(storedFiles, stored)
	}
	defer func() {
		for _, stored := range storedFiles {
			_ = stored.Close()
		}
	}()

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": "shared-files.zip"})
	response.Header().Set("Content-Disposition", disposition)
	response.Header().Set("Content-Type", "application/zip")
	archive := zip.NewWriter(response)
	usedNames := make(map[string]struct{}, len(files))
	for index, file := range files {
		name := uniqueArchiveName(safeDownloadName(file.Name), usedNames)
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			slog.Error("create public ZIP entry", "file_id", file.ID, "error", err)
			return
		}
		if _, err := io.Copy(entry, storedFiles[index]); err != nil {
			slog.Error("stream public ZIP entry", "file_id", file.ID, "error", err)
			return
		}
	}
	if err := archive.Close(); err != nil {
		slog.Error("finish public ZIP", "error", err)
	}
}

func (handler *Handler) acquireDownload(response http.ResponseWriter, request *http.Request, kind downloadKind) func() {
	if request.Method != http.MethodGet {
		return func() {}
	}
	release, ok := handler.downloads.acquire(handler.clientIPResolver(request), kind)
	if !ok {
		writeDownloadLimit(response)
		return nil
	}
	return release
}

func writeDownloadLimit(response http.ResponseWriter) {
	response.Header().Set("Retry-After", "1")
	writeError(response, http.StatusTooManyRequests, "too many concurrent downloads")
}

func (handler *Handler) openPublicFile(file PublicDownload) (*os.File, error) {
	if file.StorageKey == "" || file.StorageKey == "." || filepath.Base(file.StorageKey) != file.StorageKey || strings.ContainsAny(file.StorageKey, `/\`) {
		return nil, fmt.Errorf("invalid storage key")
	}
	stored, err := os.Open(filepath.Join(handler.uploadDirectory, file.StorageKey))
	if err != nil {
		return nil, err
	}
	stat, err := stored.Stat()
	if err != nil {
		_ = stored.Close()
		return nil, fmt.Errorf("stat stored file: %w", err)
	}
	if !stat.Mode().IsRegular() || stat.Size() != file.SizeBytes {
		_ = stored.Close()
		return nil, errors.New("stored file size or type mismatch")
	}
	return stored, nil
}

func uniqueArchiveName(name string, used map[string]struct{}) string {
	if _, exists := used[name]; !exists {
		used[name] = struct{}{}
		return name
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem = name
		extension = ""
	}
	for suffix := 2; ; suffix++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, suffix, extension)
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}
	}
}

type publicResponseWriter struct {
	http.ResponseWriter
}

func (writer publicResponseWriter) WriteHeader(status int) {
	setPublicHeaders(writer.ResponseWriter)
	writer.ResponseWriter.WriteHeader(status)
}

func (writer publicResponseWriter) Write(content []byte) (int, error) {
	setPublicHeaders(writer.ResponseWriter)
	return writer.ResponseWriter.Write(content)
}

func setPublicHeaders(response http.ResponseWriter) {
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Referrer-Policy", "no-referrer")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("X-Robots-Tag", "noindex, nofollow")
}

func safeDownloadName(name string) string {
	name = strings.ToValidUTF8(strings.ReplaceAll(name, "\\", "/"), "_")
	name = strings.Map(func(character rune) rune {
		if character < 0x20 || character == 0x7f {
			return '_'
		}
		return character
	}, name)
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == ".." {
		return "download"
	}
	return name
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func writeError(response http.ResponseWriter, status int, message string) {
	writeJSON(response, status, map[string]string{"error": message})
}
