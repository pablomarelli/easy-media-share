package shares

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (handler *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodPost && request.URL.Path == "/api/shares":
		handler.create(response, request)
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/shares/"):
		handler.owner(response, request)
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/public/shares/"):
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
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Referrer-Policy", "no-referrer")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("X-Robots-Tag", "noindex, nofollow")
	token := strings.TrimPrefix(request.URL.Path, "/api/public/shares/")
	if token == "" || strings.Contains(token, "/") {
		http.NotFound(response, request)
		return
	}
	share, err := handler.service.GetPublic(request.Context(), token)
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

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func writeError(response http.ResponseWriter, status int, message string) {
	writeJSON(response, status, map[string]string{"error": message})
}
