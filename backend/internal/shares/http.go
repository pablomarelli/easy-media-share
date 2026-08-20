package shares

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
)

type Handler struct {
	service         *Service
	uploadDirectory string
}

func NewHandler(service *Service, uploadDirectory string) *Handler {
	return &Handler{service: service, uploadDirectory: uploadDirectory}
}

func (handler *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodPost && request.URL.Path == "/api/shares":
		handler.create(response, request)
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/shares/"):
		handler.owner(response, request)
	case (request.Method == http.MethodGet || request.Method == http.MethodHead) && strings.HasPrefix(request.URL.Path, "/api/public/shares/"):
		handler.public(response, request)
	default:
		http.NotFound(response, request)
	}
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

func (handler *Handler) public(response http.ResponseWriter, request *http.Request) {
	setPublicHeaders(response)
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/api/public/shares/"), "/")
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
	if file.StorageKey == "" || file.StorageKey == "." || filepath.Base(file.StorageKey) != file.StorageKey || strings.ContainsAny(file.StorageKey, `/\`) {
		slog.Error("invalid public file storage key", "file_id", file.ID)
		http.NotFound(response, request)
		return
	}
	stored, err := os.Open(filepath.Join(handler.uploadDirectory, file.StorageKey))
	if err != nil {
		slog.Error("open public file", "file_id", file.ID, "error", err)
		http.NotFound(response, request)
		return
	}
	defer stored.Close()
	stat, err := stored.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != file.SizeBytes {
		slog.Error("validate public file", "file_id", file.ID, "error", err)
		http.NotFound(response, request)
		return
	}
	name := safeDownloadName(file.Name)
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" {
		disposition = "attachment; filename=download"
	}
	response.Header().Set("Content-Disposition", disposition)
	response.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(publicResponseWriter{ResponseWriter: response}, request, name, time.Time{}, stored)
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
