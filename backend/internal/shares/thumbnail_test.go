package shares_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestShareThumbnails(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, query := range []string{
		`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`,
		`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('share', 1, 'token', 'Images', 'active')`,
		`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('empty', 1, 'empty-token', 'No image', 'active')`,
		`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('legacy', 1, 'legacy-token', 'Legacy image', 'active')`,
		`INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes) VALUES ('image', 1, 'share', 'stored', 'photo.png', 'image/png', 0)`,
		`INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes) VALUES ('legacy-image', 1, 'legacy', 'legacy-stored', 'photo.png', 'image/png', 0)`,
		`INSERT INTO share_expected_files (id, share_id, position, original_name, content_type, size_bytes) VALUES ('pending-image', 'share', 0, 'not-ready.png', 'image/png', 1)`,
		`INSERT INTO share_expected_files (id, share_id, position, original_name, content_type, size_bytes, completed_file_id) VALUES ('expected-image', 'share', 1, 'photo.png', 'image/png', 0, 'image')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	service := shares.New(db, shares.Limits{})
	dir := t.TempDir()
	handler := auth.RequireUser(auth.AuthentikResolver{}, users.NewRepository(db))(shares.NewHandler(service, dir))
	request := func(method, path, identity string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if identity != "" {
			req.Header.Set("X-Authentik-Uid", identity)
			req.Header.Set("X-Authentik-Username", identity)
			req.Header.Set("X-Authentik-Email", identity+"@example.com")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	writeContent := func(content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "stored"), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE files SET size_bytes = ? WHERE id = 'image'`, len(content)); err != nil {
			t.Fatal(err)
		}
	}
	var original bytes.Buffer
	source := image.NewNRGBA(image.Rect(0, 0, 800, 400))
	source.SetNRGBA(400, 200, color.NRGBA{R: 255, A: 255})
	if err := png.Encode(&original, source); err != nil {
		t.Fatal(err)
	}
	writeContent(original.Bytes())
	url := "/api/shares/share/files/expected-image?thumbnail=1"
	response := request("GET", url, "owner")
	if response.Code != 200 || response.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("thumbnail: %d %v", response.Code, response.Header())
	}
	assertPublicPrivacyHeaders(t, response)
	thumbnail, err := png.Decode(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if thumbnail.Bounds().Dx() != 192 || thumbnail.Bounds().Dy() != 96 {
		t.Fatalf("wrong bounds: %v", thumbnail.Bounds())
	}
	if head := request("HEAD", url, "owner"); head.Code != 200 || head.Body.Len() != 0 {
		t.Fatalf("HEAD: %d", head.Code)
	}
	if unauthorized := request("GET", url, ""); unauthorized.Code != 401 {
		t.Fatal("thumbnail bypassed authentication")
	}
	if otherOwner := request("GET", url, "stranger"); otherOwner.Code != 404 {
		t.Fatal("thumbnail bypassed ownership")
	}
	if wrongShare := request("GET", "/api/shares/empty/files/expected-image?thumbnail=1", "owner"); wrongShare.Code != 404 {
		t.Fatal("thumbnail crossed shares")
	}
	listed, err := service.ListOwner(context.Background(), 1, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, share := range listed {
		want := map[string]string{"share": "expected-image", "empty": "", "legacy": "legacy-image"}[share.ID]
		if share.ThumbnailFileID != want {
			t.Fatalf("%s thumbnail ID %q, want %q", share.ID, share.ThumbnailFileID, want)
		}
	}
	for _, state := range []string{"revoked", "expired", "pending", "cleanup_pending"} {
		if _, err := db.Exec(`UPDATE shares SET status = ? WHERE id = 'share'`, state); err != nil {
			t.Fatal(err)
		}
		listed, err := service.ListOwner(context.Background(), 1, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, share := range listed {
			if share.ID == "share" {
				want := "expected-image"
				if state == "pending" || state == "cleanup_pending" {
					want = ""
				}
				if share.ThumbnailFileID != want {
					t.Fatalf("%s thumbnail ID %q", state, share.ThumbnailFileID)
				}
			}
		}
	}
	if _, err := db.Exec(`UPDATE shares SET status = 'active' WHERE id = 'share'`); err != nil {
		t.Fatal(err)
	}
	for _, content := range [][]byte{[]byte("<svg onload='alert(1)'/>"), []byte("<html>not an image</html>"), []byte("\x89PNG\r\n\x1a\ncorrupt")} {
		writeContent(content)
		if response := request("GET", url, "owner"); response.Code != 415 {
			t.Fatalf("unsafe/corrupt thumbnail: %d", response.Code)
		}
	}
	oversized := bytes.Clone(original.Bytes())
	binary.BigEndian.PutUint32(oversized[16:20], 100_000)
	binary.BigEndian.PutUint32(oversized[20:24], 100_000)
	binary.BigEndian.PutUint32(oversized[29:33], crc32.ChecksumIEEE(oversized[12:29]))
	writeContent(oversized)
	if response := request("GET", url, "owner"); response.Code != 415 {
		t.Fatal("oversized decoded image was accepted")
	}
}
