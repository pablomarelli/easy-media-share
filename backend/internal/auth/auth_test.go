package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestAuthentikResolverRequiresStableIdentityHeaders(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("X-Authentik-Uid", "stable-id")
	request.Header.Set("X-Authentik-Username", "pablo")
	request.Header.Set("X-Authentik-Email", "pablo@example.com")
	request.Header.Set("X-Authentik-Name", "Pablo Marelli")

	identity, err := (auth.AuthentikResolver{}).Resolve(request)
	if err != nil {
		t.Fatalf("resolve identity: %v", err)
	}
	if identity.ExternalID != "stable-id" || identity.DisplayName != "Pablo Marelli" {
		t.Fatalf("unexpected identity: %#v", identity)
	}
}

func TestAuthentikResolverRejectsMissingHeaders(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, err := (auth.AuthentikResolver{}).Resolve(request); err == nil {
		t.Fatal("expected missing identity headers to be rejected")
	}
}

func TestRequireUserAddsProvisionedUserToContext(t *testing.T) {
	t.Parallel()

	resolver := auth.DevelopmentResolver{Identity: users.Identity{
		ExternalID:  "dev-id",
		Username:    "developer",
		Email:       "developer@localhost",
		DisplayName: "Local Developer",
	}}
	middleware := auth.RequireUser(resolver, provisionerStub{})
	handler := middleware(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		user, ok := auth.UserFromContext(request.Context())
		if !ok || user.Username != "developer" {
			t.Fatalf("authenticated user missing from context: %#v", user)
		}
		response.WriteHeader(http.StatusNoContent)
	}))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d", http.StatusNoContent, response.Code)
	}
}

type provisionerStub struct{}

func (provisionerStub) Upsert(_ context.Context, identity users.Identity) (users.User, error) {
	return users.User{
		ID:          1,
		ExternalID:  identity.ExternalID,
		Username:    identity.Username,
		Email:       identity.Email,
		DisplayName: identity.DisplayName,
	}, nil
}
