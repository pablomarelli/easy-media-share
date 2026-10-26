package shares_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/clientip"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
)

func TestDownloadConcurrencyIsPerClientAndReleasesOnFailures(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('share', 1, 'token', 'Files', 'active')`); err != nil {
		t.Fatalf("insert share: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES ('file', 1, 'share', 'stored', 'file.txt', 'text/plain', 8)
	`); err != nil {
		t.Fatalf("insert file: %v", err)
	}
	uploadDirectory := t.TempDir()
	storedPath := filepath.Join(uploadDirectory, "stored")
	if err := os.WriteFile(storedPath, []byte("contents"), 0o600); err != nil {
		t.Fatalf("write stored file: %v", err)
	}
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	clientIPs := clientip.New([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	handler := shares.NewHandler(
		service,
		uploadDirectory,
		shares.WithDownloadConcurrency(1, 1),
		shares.WithClientIPResolver(clientIPs.ClientIP),
	)
	fileURL := "/api/public/shares/token/files/file"
	zipURL := "/api/public/shares/token/download"

	fileWriter, fileDone := startBlockedDownload(t, handler, fileURL, "192.0.2.1")
	assertDownloadLimited(t, serveDownload(handler, http.MethodGet, fileURL, "192.0.2.1"))
	assertDownloadLimited(t, serveDownload(handler, http.MethodGet, fileURL+"?preview=1", "192.0.2.1"))
	if response := serveDownload(handler, http.MethodHead, fileURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("HEAD consumed file capacity: %d", response.Code)
	}
	if response := serveDownload(handler, http.MethodGet, fileURL, "192.0.2.2"); response.Code != http.StatusOK {
		t.Fatalf("different client shared file capacity: %d", response.Code)
	}
	if response := serveDownload(handler, http.MethodGet, zipURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("file download consumed ZIP capacity: %d", response.Code)
	}
	close(fileWriter.unblock)
	<-fileDone
	if response := serveDownload(handler, http.MethodGet, fileURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("failed file stream did not release capacity: %d", response.Code)
	}

	zipWriter, zipDone := startBlockedDownload(t, handler, zipURL, "192.0.2.1")
	assertDownloadLimited(t, serveDownload(handler, http.MethodGet, zipURL, "192.0.2.1"))
	if response := serveDownload(handler, http.MethodHead, zipURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("HEAD consumed ZIP capacity: %d", response.Code)
	}
	if response := serveDownload(handler, http.MethodGet, fileURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("ZIP download consumed file capacity: %d", response.Code)
	}
	close(zipWriter.unblock)
	<-zipDone
	if response := serveDownload(handler, http.MethodGet, zipURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("failed ZIP stream did not release capacity: %d", response.Code)
	}

	if err := os.Remove(storedPath); err != nil {
		t.Fatalf("remove stored file: %v", err)
	}
	if response := serveDownload(handler, http.MethodGet, fileURL, "192.0.2.1"); response.Code != http.StatusNotFound {
		t.Fatalf("expected missing file status %d, got %d", http.StatusNotFound, response.Code)
	}
	if err := os.WriteFile(storedPath, []byte("contents"), 0o600); err != nil {
		t.Fatalf("restore stored file: %v", err)
	}
	if response := serveDownload(handler, http.MethodGet, fileURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("file-open failure did not release capacity: %d", response.Code)
	}
	if err := os.Remove(storedPath); err != nil {
		t.Fatalf("remove ZIP source: %v", err)
	}
	if response := serveDownload(handler, http.MethodGet, zipURL, "192.0.2.1"); response.Code != http.StatusNotFound {
		t.Fatalf("expected missing ZIP source status %d, got %d", http.StatusNotFound, response.Code)
	}
	if err := os.WriteFile(storedPath, []byte("contents"), 0o600); err != nil {
		t.Fatalf("restore ZIP source: %v", err)
	}
	if response := serveDownload(handler, http.MethodGet, zipURL, "192.0.2.1"); response.Code != http.StatusOK {
		t.Fatalf("ZIP-open failure did not release capacity: %d", response.Code)
	}

	unsupported := serveDownload(handler, http.MethodPost, "/api/public/shares/token", "192.0.2.1")
	assertPublicPrivacyHeaders(t, unsupported)
}

type blockingResponseWriter struct {
	header  http.Header
	started chan struct{}
	unblock chan struct{}
	once    sync.Once
}

func (writer *blockingResponseWriter) Header() http.Header {
	return writer.header
}

func (writer *blockingResponseWriter) WriteHeader(int) {}

func (writer *blockingResponseWriter) Write([]byte) (int, error) {
	writer.once.Do(func() { close(writer.started) })
	<-writer.unblock
	return 0, io.ErrClosedPipe
}

func startBlockedDownload(t *testing.T, handler http.Handler, path, client string) (*blockingResponseWriter, <-chan struct{}) {
	t.Helper()
	writer := &blockingResponseWriter{
		header:  make(http.Header),
		started: make(chan struct{}),
		unblock: make(chan struct{}),
	}
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(writer, downloadRequest(http.MethodGet, path, client))
		close(done)
	}()
	<-writer.started
	return writer, done
}

func serveDownload(handler http.Handler, method, path, client string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, downloadRequest(method, path, client))
	return response
}

func downloadRequest(method, path, client string) *http.Request {
	request := httptest.NewRequest(method, path, nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Set("X-Forwarded-For", client)
	return request
}

func assertDownloadLimited(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "1" {
		t.Fatalf("unexpected limit response: status=%d headers=%v body=%q", response.Code, response.Header(), response.Body.String())
	}
	assertPublicPrivacyHeaders(t, response)
}

func assertPublicPrivacyHeaders(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	for name, want := range map[string]string{
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
		"X-Robots-Tag":           "noindex, nofollow",
	} {
		if got := response.Header().Get(name); got != want {
			t.Fatalf("unexpected %s header %q, want %q", name, got, want)
		}
	}
}
