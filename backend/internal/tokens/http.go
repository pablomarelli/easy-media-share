package tokens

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
	case request.Method == http.MethodGet && request.URL.Path == "/api/tokens":
		handler.list(response, request)
	case request.Method == http.MethodPost && request.URL.Path == "/api/tokens":
		handler.create(response, request)
	case request.Method == http.MethodDelete && strings.HasPrefix(request.URL.Path, "/api/tokens/"):
		handler.delete(response, request)
	default:
		http.NotFound(response, request)
	}
}

func (handler *Handler) list(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	items, err := handler.service.List(request.Context(), user.ID)
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not list api tokens")
		return
	}
	writeJSON(response, http.StatusOK, items)
}

func (handler *Handler) create(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	decoder := json.NewDecoder(io.LimitReader(request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(response, http.StatusBadRequest, "invalid token request")
		return
	}
	created, err := handler.service.Create(request.Context(), user.ID, input.Name)
	if errors.Is(err, ErrInvalid) {
		writeError(response, http.StatusBadRequest, "token name must be 1 to 80 characters")
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not create api token")
		return
	}
	writeJSON(response, http.StatusCreated, created)
}

func (handler *Handler) delete(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	id := strings.TrimPrefix(request.URL.Path, "/api/tokens/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(response, request)
		return
	}
	err := handler.service.Delete(request.Context(), user.ID, id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(response, request)
		return
	}
	if err != nil {
		writeError(response, http.StatusInternalServerError, "could not revoke api token")
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(http.StatusNoContent)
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
