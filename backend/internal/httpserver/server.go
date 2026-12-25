package httpserver

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
)

type healthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

type Option func(*serverOptions)

type serverOptions struct {
	tokenHandler http.Handler
}

func WithTokenHandler(handler http.Handler) Option {
	return func(opts *serverOptions) {
		opts.tokenHandler = handler
	}
}

func New(frontend fs.FS, version string, authenticate auth.Middleware, uploadHandler http.Handler, uploadConfig http.HandlerFunc, shareHandler http.Handler, options ...Option) http.Handler {
	var opts serverOptions
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		response.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(response).Encode(healthResponse{Status: "ok", Version: version})
	})
	mux.Handle("/api/public/shares/", shareHandler)
	mux.Handle("/api/public/", http.NotFoundHandler())

	protectedAPI := http.NewServeMux()
	protectedAPI.HandleFunc("GET /api/me", currentUser)
	protectedAPI.HandleFunc("GET /api/uploads/config", uploadConfig)
	protectedAPI.Handle("/api/uploads/", uploadHandler)
	protectedAPI.Handle("/api/shares", shareHandler)
	protectedAPI.Handle("/api/shares/", shareHandler)
	if opts.tokenHandler != nil {
		protectedAPI.Handle("/api/tokens", opts.tokenHandler)
		protectedAPI.Handle("/api/tokens/", opts.tokenHandler)
	}
	protectedAPI.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/api/", authenticate(protectedAPI))

	spa := spaHandler(frontend)
	mux.Handle("/assets/", spa)
	mux.Handle("/s/", publicPageHeaders(spa))
	mux.Handle("/", authenticate(spa))

	return mux
}

func publicPageHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Cache-Control", "no-store")
		response.Header().Set("Referrer-Policy", "no-referrer")
		response.Header().Set("X-Content-Type-Options", "nosniff")
		response.Header().Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(response, request)
	})
}

func currentUser(response http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		http.Error(response, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	response.Header().Set("Content-Type", "application/json")
	response.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(response).Encode(user)
}

func spaHandler(frontend fs.FS) http.Handler {
	files := http.FileServerFS(frontend)

	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			response.Header().Set("Allow", "GET, HEAD")
			http.Error(response, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		requestedPath := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
		if requestedPath == "." {
			requestedPath = "index.html"
		}

		if info, err := fs.Stat(frontend, requestedPath); err == nil && !info.IsDir() {
			files.ServeHTTP(response, request)
			return
		}

		if !strings.Contains(request.Header.Get("Accept"), "text/html") {
			http.NotFound(response, request)
			return
		}

		fallback := request.Clone(request.Context())
		fallback.URL.Path = "/"
		files.ServeHTTP(response, fallback)
	})
}
