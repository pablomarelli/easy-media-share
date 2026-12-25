package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

var ErrUnauthenticated = errors.New("authentication required")

type Resolver interface {
	Resolve(*http.Request) (users.Identity, error)
}

type AuthentikResolver struct{}

func (AuthentikResolver) Resolve(request *http.Request) (users.Identity, error) {
	externalID := strings.TrimSpace(request.Header.Get("X-Authentik-Uid"))
	username := strings.TrimSpace(request.Header.Get("X-Authentik-Username"))
	email := strings.TrimSpace(request.Header.Get("X-Authentik-Email"))
	displayName := strings.TrimSpace(request.Header.Get("X-Authentik-Name"))

	if externalID == "" || username == "" || email == "" {
		return users.Identity{}, ErrUnauthenticated
	}
	if displayName == "" {
		displayName = username
	}

	return users.Identity{
		ExternalID:  externalID,
		Username:    username,
		Email:       email,
		DisplayName: displayName,
	}, nil
}

type DevelopmentResolver struct {
	Identity users.Identity
}

func (resolver DevelopmentResolver) Resolve(*http.Request) (users.Identity, error) {
	return resolver.Identity, nil
}

type UserProvisioner interface {
	Upsert(context.Context, users.Identity) (users.User, error)
}

type TokenAuthenticator interface {
	AuthenticateToken(context.Context, string) (users.User, error)
}

type Middleware func(http.Handler) http.Handler

func RequireUser(resolver Resolver, provisioner UserProvisioner) Middleware {
	return RequireUserWithTokens(resolver, provisioner, nil)
}

func RequireUserWithTokens(resolver Resolver, provisioner UserProvisioner, tokenAuth TokenAuthenticator) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if rawToken, hasBearer := bearerToken(request); hasBearer {
				if tokenAuth == nil {
					writeError(response, http.StatusUnauthorized, "authentication required")
					return
				}
				user, err := tokenAuth.AuthenticateToken(request.Context(), rawToken)
				if err != nil {
					writeError(response, http.StatusUnauthorized, "authentication required")
					return
				}
				ctx := context.WithValue(request.Context(), userContextKey{}, user)
				next.ServeHTTP(response, request.WithContext(ctx))
				return
			}

			identity, err := resolver.Resolve(request)
			if err != nil {
				writeError(response, http.StatusUnauthorized, "authentication required")
				return
			}

			user, err := provisioner.Upsert(request.Context(), identity)
			if err != nil {
				slog.Error("provision authenticated user", "error", err)
				writeError(response, http.StatusInternalServerError, "could not provision user")
				return
			}

			ctx := context.WithValue(request.Context(), userContextKey{}, user)
			next.ServeHTTP(response, request.WithContext(ctx))
		})
	}
}

func bearerToken(request *http.Request) (string, bool) {
	header := strings.TrimSpace(request.Header.Get("Authorization"))
	if header == "" {
		return "", false
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", true
	}
	return token, true
}

func UserFromContext(ctx context.Context) (users.User, bool) {
	user, ok := ctx.Value(userContextKey{}).(users.User)
	return user, ok
}

type userContextKey struct{}

func writeError(response http.ResponseWriter, status int, message string) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(map[string]string{"error": message})
}
