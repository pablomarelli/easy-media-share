package httpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestHealth(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/health", "")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}

	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if body.Status != "ok" || body.Version != "test" {
		t.Fatalf("unexpected health response: %#v", body)
	}
}

func TestServesFrontendAsset(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/assets/app.js", "application/javascript")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
}

func TestFallsBackToSPAForBrowserRoute(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/settings", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
}

func TestMissingAPIIsNotHandledBySPA(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/missing", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, response.StatusCode)
	}
}

func TestCurrentUser(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/me", "application/json")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
	var user users.User
	if err := json.NewDecoder(response.Body).Decode(&user); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if user.Username != "developer" {
		t.Fatalf("unexpected user: %#v", user)
	}
}

func TestManagementRoutesRequireAuthentication(t *testing.T) {
	t.Parallel()

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON)
	response := request(t, server, http.MethodGet, "/api/me", "application/json")
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.StatusCode)
	}
}

func TestPublicShareRoutesDoNotRequireAuthentication(t *testing.T) {
	t.Parallel()

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON)
	response := request(t, server, http.MethodGet, "/s/public-token", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
}

func testServer() http.Handler {
	resolver := auth.DevelopmentResolver{Identity: users.Identity{
		ExternalID:  "dev-id",
		Username:    "developer",
		Email:       "developer@localhost",
		DisplayName: "Local Developer",
	}}
	return httpserver.New(testFrontend(), "test", auth.RequireUser(resolver, provisionerStub{}), http.NotFoundHandler(), emptyJSON)
}

func emptyJSON(response http.ResponseWriter, _ *http.Request) {
	response.Header().Set("Content-Type", "application/json")
	_, _ = response.Write([]byte("{}"))
}

func testFrontend() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><title>Easy Media Share</title>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('ready')")},
	}
}

func request(t *testing.T, handler http.Handler, method, target, accept string) *http.Response {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(method, server.URL+target, nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}

	return response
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
