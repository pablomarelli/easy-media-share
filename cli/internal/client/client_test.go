package client_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pablomarelli/easy-media-share/cli/internal/client"
)

func TestShareFilesUploadsViaTusAndUpdatesMetadata(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "hello.txt")
	payload := []byte("0123456789abcdef") // 16 bytes -> 3 chunks with chunkSize 6
	if err := os.WriteFile(filePath, payload, 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	var received []byte
	var patchTitle string
	var sawAuth bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ems_testtoken" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		sawAuth = true

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/uploads/config":
			_ = json.NewEncoder(w).Encode(client.UploadConfig{
				MaxFileSize:     1024,
				MaxDropSize:     2048,
				MaxFilesPerDrop: 10,
				ChunkSize:       6,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/shares":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(client.OwnerShare{
				ID:     "share-1",
				Status: "pending",
				Title:  "Shared files",
				Files: []client.ExpectedFile{
					{ID: "exp-1", Position: 0, Name: "hello.txt", ContentType: "text/plain", SizeBytes: int64(len(payload))},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/uploads/":
			if r.Header.Get("Tus-Resumable") != "1.0.0" {
				t.Errorf("missing Tus-Resumable header")
			}
			if !strings.Contains(r.Header.Get("Upload-Metadata"), "shareId ") {
				t.Errorf("missing shareId in Upload-Metadata: %q", r.Header.Get("Upload-Metadata"))
			}
			w.Header().Set("Location", "/api/uploads/up-1")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/uploads/up-1":
			offset, _ := strconv.Atoi(r.Header.Get("Upload-Offset"))
			if offset != len(received) {
				w.WriteHeader(http.StatusConflict)
				return
			}
			chunk, _ := io.ReadAll(r.Body)
			received = append(received, chunk...)
			w.Header().Set("Upload-Offset", strconv.Itoa(len(received)))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/shares/share-1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchTitle, _ = body["title"].(string)
			_ = json.NewEncoder(w).Encode(client.OwnerShare{
				ID:             "share-1",
				Status:         "active",
				Title:          patchTitle,
				PublicToken:    "tok123",
				PublicPath:     "/s/tok123",
				CompletedFiles: 1,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	c := client.New(server.URL, "ems_testtoken")
	var lastSent int64
	res, err := c.ShareFiles(context.Background(), []string{filePath}, client.ShareOptions{
		Title: "CLI Upload",
		OnProgress: func(_, _ int, _ string, sent, _ int64) {
			lastSent = sent
		},
	})
	if err != nil {
		t.Fatalf("ShareFiles failed: %v", err)
	}
	if !sawAuth {
		t.Fatal("expected bearer auth header")
	}
	if string(received) != string(payload) {
		t.Fatalf("uploaded bytes mismatch: got %q, want %q", received, payload)
	}
	if lastSent != int64(len(payload)) {
		t.Fatalf("expected final progress %d, got %d", len(payload), lastSent)
	}
	if res.PublicURL != server.URL+"/s/tok123" || res.Share.Title != "CLI Upload" {
		t.Fatalf("unexpected share result: %#v", res)
	}
}
