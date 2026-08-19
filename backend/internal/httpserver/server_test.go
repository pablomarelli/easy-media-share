package httpserver_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestShareHTTPVisibilityAndOwnership(t *testing.T) {
	db, shareService, ownerServer := shareTestServer(t, 1)
	createResponse := requestBody(t, ownerServer, http.MethodPost, "/api/shares", `{
		"files": [
			{"name":"first.txt","contentType":"text/plain","sizeBytes":5},
			{"name":"second.txt","contentType":"text/plain","sizeBytes":6}
		]
	}`)
	defer createResponse.Body.Close()
	if createResponse.StatusCode != http.StatusCreated {
		t.Fatalf("expected create status %d, got %d", http.StatusCreated, createResponse.StatusCode)
	}
	var pending shares.OwnerShare
	if err := json.NewDecoder(createResponse.Body).Decode(&pending); err != nil {
		t.Fatalf("decode pending share: %v", err)
	}
	if pending.Status != shares.StatusPending || pending.PublicToken != "" || pending.PublicPath != "" {
		t.Fatalf("pending response exposed a public link: %#v", pending)
	}

	var pendingToken string
	if err := db.QueryRow("SELECT public_token FROM shares WHERE id = ?", pending.ID).Scan(&pendingToken); err != nil {
		t.Fatalf("load pending token for public request: %v", err)
	}
	pendingPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer pendingPublic.Body.Close()
	unknownPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/unknown", "application/json")
	defer unknownPublic.Body.Close()
	if pendingPublic.StatusCode != http.StatusNotFound || unknownPublic.StatusCode != http.StatusNotFound {
		t.Fatalf("pending and unknown tokens must both be hidden, got %d and %d", pendingPublic.StatusCode, unknownPublic.StatusCode)
	}

	_, _, otherOwnerServer := shareTestServerWithDatabase(t, db, shareService, 2)
	otherOwner := request(t, otherOwnerServer, http.MethodGet, "/api/shares/"+pending.ID, "application/json")
	defer otherOwner.Body.Close()
	if otherOwner.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed status %d for another owner, got %d", http.StatusNotFound, otherOwner.StatusCode)
	}

	for index, expected := range pending.ExpectedFiles {
		contents := []string{"first", "second"}[index]
		uploadID := "upload-" + expected.ID
		if err := shareService.ReserveUpload(context.Background(), 1, pending.ID, expected.ID, uploadID, expected.Name, expected.ContentType, int64(len(contents))); err != nil {
			t.Fatalf("reserve expected file: %v", err)
		}
		if err := shareService.CompleteUpload(context.Background(), 1, pending.ID, expected.ID, shares.CompletedFile{
			ID: uploadID, AttemptID: uploadID, StorageKey: uploadID,
			Name: expected.Name, ContentType: expected.ContentType, SizeBytes: int64(len(contents)),
		}); err != nil {
			t.Fatalf("complete expected file: %v", err)
		}
	}
	activePublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer activePublic.Body.Close()
	if activePublic.StatusCode != http.StatusOK {
		t.Fatalf("expected active public status %d, got %d", http.StatusOK, activePublic.StatusCode)
	}
}

func TestCreateShareRequiresAuthentication(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, shares.NewHandler(service))
	response := requestBody(t, server, http.MethodPost, "/api/shares", `{"files":[{"name":"file.txt","sizeBytes":1}]}`)
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.StatusCode)
	}
}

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

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
	response := request(t, server, http.MethodGet, "/api/me", "application/json")
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.StatusCode)
	}
}

func TestPublicShareRoutesDoNotRequireAuthentication(t *testing.T) {
	t.Parallel()

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
	response := request(t, server, http.MethodGet, "/s/public-token", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
	if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("public share page is missing privacy headers: %v", response.Header)
	}
}

func testServer() http.Handler {
	resolver := auth.DevelopmentResolver{Identity: users.Identity{
		ExternalID:  "dev-id",
		Username:    "developer",
		Email:       "developer@localhost",
		DisplayName: "Local Developer",
	}}
	return httpserver.New(testFrontend(), "test", auth.RequireUser(resolver, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
}

func shareTestServer(t *testing.T, ownerID int64) (*sql.DB, *shares.Service, http.Handler) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for id := int64(1); id <= 2; id++ {
		if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (?, ?, ?, ?, ?)`, id, id, "user", "user@example.com", "User"); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	return shareTestServerWithDatabase(t, db, service, ownerID)
}

func shareTestServerWithDatabase(t *testing.T, db *sql.DB, service *shares.Service, ownerID int64) (*sql.DB, *shares.Service, http.Handler) {
	t.Helper()
	resolver := auth.DevelopmentResolver{Identity: users.Identity{ExternalID: "test", Username: "test", Email: "test@example.com", DisplayName: "Test"}}
	authenticate := auth.RequireUser(resolver, provisionerStub{id: ownerID})
	server := httpserver.New(testFrontend(), "test", authenticate, http.NotFoundHandler(), emptyJSON, shares.NewHandler(service))
	return db, service, server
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

func requestBody(t *testing.T, handler http.Handler, method, target, body string) *http.Response {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	req, err := http.NewRequest(method, server.URL+target, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	return response
}

type provisionerStub struct{ id int64 }

func (stub provisionerStub) Upsert(_ context.Context, identity users.Identity) (users.User, error) {
	id := int64(1)
	if stub.id != 0 {
		id = stub.id
	}
	return users.User{
		ID:          id,
		ExternalID:  identity.ExternalID,
		Username:    identity.Username,
		Email:       identity.Email,
		DisplayName: identity.DisplayName,
	}, nil
}
