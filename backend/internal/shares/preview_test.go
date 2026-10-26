package shares_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestFilePreviews(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, query := range []string{
		`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`,
		`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('share', 1, 'token', 'Files', 'active')`,
		`INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes) VALUES ('stored-file', 1, 'share', 'stored', 'photo.png', 'image/png', 8)`,
		`INSERT INTO share_expected_files (id, share_id, position, original_name, content_type, size_bytes, completed_file_id) VALUES ('expected-file', 'share', 0, 'photo.png', 'image/png', 8, 'stored-file')`,
		`INSERT INTO share_expected_files (id, share_id, position, original_name, content_type, size_bytes) VALUES ('unfinished', 'share', 1, 'unfinished.png', 'image/png', 8)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	content := "\x89PNG\r\n\x1a\n"
	if err := os.WriteFile(filepath.Join(dir, "stored"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := shares.NewHandler(shares.New(db, shares.Limits{}), dir)
	protected := auth.RequireUser(auth.AuthentikResolver{}, users.NewRepository(db))(handler)
	request := func(method, path, owner, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if owner != "" {
			req.Header.Set("X-Authentik-Uid", owner)
			req.Header.Set("X-Authentik-Username", owner)
			req.Header.Set("X-Authentik-Email", owner+"@example.com")
		}
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		response := httptest.NewRecorder()
		if strings.HasPrefix(path, "/api/public/") {
			handler.ServeHTTP(response, req)
		} else {
			protected.ServeHTTP(response, req)
		}
		return response
	}
	public := "/api/public/shares/token/files/stored-file"
	owner := "/api/shares/share/files/expected-file"
	for _, path := range []string{public, owner} {
		response := request("GET", path+"?preview=1", "owner", "")
		if response.Code != 200 || response.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(response.Header().Get("Content-Disposition"), "inline;") || response.Body.String() != content {
			t.Fatalf("preview failed: %d %v %q", response.Code, response.Header(), response.Body.String())
		}
		assertPublicPrivacyHeaders(t, response)
		if !strings.Contains(response.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("missing preview sandbox")
		}
		ranged := request("GET", path+"?preview=1", "owner", "bytes=0-3")
		if ranged.Code != 206 || ranged.Body.String() != content[:4] {
			t.Fatalf("range failed: %d %q", ranged.Code, ranged.Body.String())
		}
		head := request("HEAD", path+"?preview=1", "owner", "")
		if head.Code != 200 || head.Body.Len() != 0 {
			t.Fatalf("HEAD failed: %d", head.Code)
		}
		download := request("GET", path, "owner", "")
		if download.Code != 200 || download.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatal("download behavior changed")
		}
	}
	for _, test := range []struct {
		path, owner string
		status      int
	}{
		{owner + "?preview=1", "", 401},
		{owner + "?preview=1", "stranger", 404},
		{"/api/shares/other/files/expected-file?preview=1", "owner", 404},
		{"/api/shares/share/files/unfinished?preview=1", "owner", 404},
		{"/api/shares/share/files/stored-file?preview=1", "owner", 404},
		{"/api/public/shares/wrong/files/stored-file?preview=1", "", 404},
	} {
		if response := request("GET", test.path, test.owner, ""); response.Code != test.status {
			t.Fatalf("%s: got %d, want %d", test.path, response.Code, test.status)
		}
	}
	for _, state := range []string{"revoked", "expired", "cleanup_pending"} {
		if _, err := db.Exec(`UPDATE shares SET status = ? WHERE id = 'share'`, state); err != nil {
			t.Fatal(err)
		}
		if response := request("GET", public+"?preview=1", "", ""); response.Code != 404 {
			t.Fatalf("public preview bypassed %s", state)
		}
		want := 200
		if state == "cleanup_pending" {
			want = 404
		}
		if response := request("GET", owner+"?preview=1", "owner", ""); response.Code != want {
			t.Fatalf("owner preview in %s: %d", state, response.Code)
		}
	}
	if _, err := db.Exec(`UPDATE shares SET status = 'active', expires_at = 1 WHERE id = 'share'`); err != nil {
		t.Fatal(err)
	}
	if response := request("GET", public+"?preview=1", "", ""); response.Code != 404 {
		t.Fatal("preview bypassed expiration")
	}
	if _, err := db.Exec(`UPDATE shares SET expires_at = NULL WHERE id = 'share'`); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		content, contentType string
		status               int
	}{
		{"%PDF-1.7\nexample", "application/pdf", 200},
		{"ID3\x04\x00\x00\x00\x00\x00\x00", "audio/mpeg", 200},
		{"<!DOCTYPE html><script>alert(1)</script>", "", 415},
		{"<svg xmlns=\"http://www.w3.org/2000/svg\" onload=\"alert(1)\"/>", "", 415},
		{"plain text", "", 415},
	} {
		if err := os.WriteFile(filepath.Join(dir, "stored"), []byte(test.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE files SET size_bytes = ? WHERE id = 'stored-file'`, len(test.content)); err != nil {
			t.Fatal(err)
		}
		response := request("GET", public+"?preview=1", "", "")
		if response.Code != test.status || (test.contentType != "" && response.Header().Get("Content-Type") != test.contentType) {
			t.Fatalf("sniff %q: %d %v", test.content, response.Code, response.Header())
		}
	}
}
