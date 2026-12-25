package tokens_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/tokens"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestTokenHTTPCreateAuthenticateListAndRevoke(t *testing.T) {
	t.Parallel()

	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()

	userRepo := users.NewRepository(db)
	tokenService := tokens.New(db)
	authenticate := auth.RequireUserWithTokens(auth.AuthentikResolver{}, userRepo, tokenService)

	handler := httpserver.New(
		fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")}},
		"test",
		authenticate,
		http.NotFoundHandler(),
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) },
		http.NotFoundHandler(),
		httpserver.WithTokenHandler(tokens.NewHandler(tokenService)),
	)
	server := httptest.NewServer(handler)
	defer server.Close()

	// Create token authenticated via Authentik headers
	createReq, _ := http.NewRequest(http.MethodPost, server.URL+"/api/tokens", bytes.NewBufferString(`{"name":"Laptop"}`))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("X-Authentik-Uid", "uid-1")
	createReq.Header.Set("X-Authentik-Username", "pablo")
	createReq.Header.Set("X-Authentik-Email", "pablo@example.com")
	createReq.Header.Set("X-Authentik-Name", "Pablo")

	createResp, err := server.Client().Do(createReq)
	if err != nil {
		t.Fatalf("create token request: %v", err)
	}
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", createResp.StatusCode)
	}
	var created tokens.CreatedToken
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created token: %v", err)
	}
	if created.Secret == "" || created.ID == "" {
		t.Fatalf("expected token secret and id, got %#v", created)
	}

	// Authenticate /api/me using ONLY the Bearer token (no Authentik headers)
	meReq, _ := http.NewRequest(http.MethodGet, server.URL+"/api/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+created.Secret)
	meResp, err := server.Client().Do(meReq)
	if err != nil {
		t.Fatalf("me request: %v", err)
	}
	defer meResp.Body.Close()
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", meResp.StatusCode)
	}
	var me users.User
	if err := json.NewDecoder(meResp.Body).Decode(&me); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if me.Username != "pablo" {
		t.Fatalf("expected username pablo, got %#v", me)
	}

	// Invalid Bearer token must fail closed with 401 even if Authentik headers are present
	badReq, _ := http.NewRequest(http.MethodGet, server.URL+"/api/me", nil)
	badReq.Header.Set("Authorization", "Bearer ems_invalid")
	badReq.Header.Set("X-Authentik-Uid", "uid-1")
	badReq.Header.Set("X-Authentik-Username", "pablo")
	badReq.Header.Set("X-Authentik-Email", "pablo@example.com")
	badResp, err := server.Client().Do(badReq)
	if err != nil {
		t.Fatalf("bad bearer request: %v", err)
	}
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad bearer token, got %d", badResp.StatusCode)
	}

	// Revoke token
	delReq, _ := http.NewRequest(http.MethodDelete, server.URL+"/api/tokens/"+created.ID, nil)
	delReq.Header.Set("Authorization", "Bearer "+created.Secret)
	delResp, err := server.Client().Do(delReq)
	if err != nil {
		t.Fatalf("delete token request: %v", err)
	}
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 deleting token, got %d", delResp.StatusCode)
	}

	// Revoked token no longer works
	revokedReq, _ := http.NewRequest(http.MethodGet, server.URL+"/api/me", nil)
	revokedReq.Header.Set("Authorization", "Bearer "+created.Secret)
	revokedResp, err := server.Client().Do(revokedReq)
	if err != nil {
		t.Fatalf("revoked request: %v", err)
	}
	defer revokedResp.Body.Close()
	if revokedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", revokedResp.StatusCode)
	}
}
