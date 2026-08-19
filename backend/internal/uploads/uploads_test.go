package uploads_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/uploads"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestCompletedUploadPersistsMetadata(t *testing.T) {
	db, handler := testHandler(t, 2, 10)
	location := createUpload(t, handler, 1, "hello.txt", "batch-1", 5)
	var filesBeforeCompletion int
	if err := db.QueryRow("SELECT COUNT(*) FROM files").Scan(&filesBeforeCompletion); err != nil {
		t.Fatalf("count incomplete files: %v", err)
	}
	if filesBeforeCompletion != 0 {
		t.Fatalf("expected incomplete upload metadata not to be persisted, got %d files", filesBeforeCompletion)
	}

	request := httptest.NewRequest(http.MethodPatch, location, bytes.NewBufferString("hello"))
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Offset", "0")
	request.Header.Set("Content-Type", "application/offset+octet-stream")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected completed upload status %d, got %d: %s", http.StatusNoContent, response.Code, response.Body.String())
	}

	var ownerID int64
	var name, contentType string
	var size int64
	err := db.QueryRow("SELECT owner_id, original_name, content_type, size_bytes FROM files").Scan(&ownerID, &name, &contentType, &size)
	if err != nil {
		t.Fatalf("read completed file: %v", err)
	}
	if ownerID != 1 || name != "hello.txt" || contentType != "text/plain" || size != 5 {
		t.Fatalf("unexpected completed file: owner=%d name=%q type=%q size=%d", ownerID, name, contentType, size)
	}
}

func TestUploadEnforcesOwnership(t *testing.T) {
	_, handler := testHandler(t, 2, 10)
	location := createUpload(t, handler, 1, "private.txt", "batch-1", 5)

	request := httptest.NewRequest(http.MethodHead, location, nil)
	request = request.WithContext(withUser(request.Context(), 2))
	request.Header.Set("Tus-Resumable", "1.0.0")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("expected status %d for another owner, got %d", http.StatusNotFound, response.Code)
	}
}

func TestUploadEnforcesDropCount(t *testing.T) {
	_, handler := testHandler(t, 1, 10)
	createUpload(t, handler, 1, "first.txt", "batch-1", 1)

	request := newCreateRequest("second.txt", "batch-1", 1)
	request = request.WithContext(withUser(request.Context(), 1))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status %d, got %d: %s", http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
	}
}

func TestUploadRejectsOversizedFile(t *testing.T) {
	_, handler := testHandler(t, 2, 20)
	request := newCreateRequest("large.bin", "batch-1", 11)
	request = request.WithContext(withUser(request.Context(), 1))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status %d, got %d: %s", http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
	}
}

func TestUploadRejectsMissingMetadata(t *testing.T) {
	_, handler := testHandler(t, 2, 10)
	request := httptest.NewRequest(http.MethodPost, uploads.BasePath, nil)
	request = request.WithContext(withUser(request.Context(), 1))
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Length", "1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, response.Code, response.Body.String())
	}
}

func TestUploadRejectsMissingAuthentication(t *testing.T) {
	_, service := testService(t, 2, 10)
	response := httptest.NewRecorder()
	service.ServeHTTP(response, newCreateRequest("file.txt", "batch-1", 1))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.Code)
	}
}

func testHandler(t *testing.T, maxFiles int, maxDropSize int64) (*sql.DB, http.Handler) {
	t.Helper()
	db, service := testService(t, maxFiles, maxDropSize)
	return db, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if _, ok := auth.UserFromContext(request.Context()); !ok {
			request = request.WithContext(withUser(request.Context(), 1))
		}
		service.ServeHTTP(response, request)
	})
}

func testService(t *testing.T, maxFiles int, maxDropSize int64) (*sql.DB, *uploads.Service) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, id := range []int64{1, 2} {
		_, err = db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (?, ?, ?, ?, ?)`, id, "user-"+strconv.FormatInt(id, 10), "user", "user@example.com", "User")
		if err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	service, err := uploads.New(db, filepath.Join(t.TempDir(), "uploads"), uploads.Limits{
		MaxFileSize:     10,
		MaxDropSize:     maxDropSize,
		MaxFilesPerDrop: maxFiles,
		ChunkSize:       5,
	}, time.Hour)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	return db, service
}

func createUpload(t *testing.T, handler http.Handler, ownerID int64, filename, batchID string, size int64) string {
	t.Helper()
	request := newCreateRequest(filename, batchID, size)
	request = request.WithContext(withUser(request.Context(), ownerID))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected upload creation status %d, got %d: %s", http.StatusCreated, response.Code, response.Body.String())
	}
	return response.Header().Get("Location")
}

func newCreateRequest(filename, batchID string, size int64) *http.Request {
	request := httptest.NewRequest(http.MethodPost, uploads.BasePath, nil)
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Length", strconv.FormatInt(size, 10))
	request.Header.Set("Upload-Metadata", metadata("filename", filename)+","+metadata("batchId", batchID)+","+metadata("filetype", "text/plain"))
	return request
}

func metadata(key, value string) string {
	return key + " " + base64.StdEncoding.EncodeToString([]byte(value))
}

func withUser(ctx context.Context, id int64) context.Context {
	resolver := auth.DevelopmentResolver{Identity: users.Identity{ExternalID: "test", Username: "test", Email: "test@example.com", DisplayName: "Test"}}
	middleware := auth.RequireUser(resolver, fixedProvisioner{id: id})
	var captured context.Context
	middleware(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		captured = request.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	return captured
}

type fixedProvisioner struct{ id int64 }

func (provisioner fixedProvisioner) Upsert(_ context.Context, identity users.Identity) (users.User, error) {
	return users.User{ID: provisioner.id, ExternalID: identity.ExternalID, Username: identity.Username, Email: identity.Email, DisplayName: identity.DisplayName}, nil
}
