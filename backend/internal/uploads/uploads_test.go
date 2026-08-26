package uploads_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/uploads"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestTusCompletionActivatesShareOnlyAfterEntireManifestCompletes(t *testing.T) {
	db, uploadService := testDatabaseAndUploadService(t, 2, 20)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{
		{Name: "first.txt", ContentType: "text/plain", SizeBytes: 5},
		{Name: "second.txt", ContentType: "text/plain", SizeBytes: 6},
	})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(uploadService)

	first := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "first.txt", 5)
	completeUpload(t, handler, first, "hello")
	partial, err := shareService.GetOwner(context.Background(), 1, pending.ID)
	if err != nil {
		t.Fatalf("get partially completed share: %v", err)
	}
	if partial.Status != shares.StatusPending || partial.PublicPath != "" {
		t.Fatalf("share published after only one upload: %#v", partial)
	}

	second := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[1].ID, "second.txt", 6)
	completeUpload(t, handler, second, "second")
	active, err := shareService.GetOwner(context.Background(), 1, pending.ID)
	if err != nil {
		t.Fatalf("get completed share: %v", err)
	}
	if active.Status != shares.StatusActive || active.PublicPath == "" {
		t.Fatalf("share did not publish after every upload: %#v", active)
	}
}

func TestCompletedUploadPersistsMetadata(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 2, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 2})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "hello.txt", ContentType: "text/plain", SizeBytes: 5}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "hello.txt", 5)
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
	err = db.QueryRow("SELECT owner_id, original_name, content_type, size_bytes FROM files").Scan(&ownerID, &name, &contentType, &size)
	if err != nil {
		t.Fatalf("read completed file: %v", err)
	}
	if ownerID != 1 || name != "hello.txt" || contentType != "text/plain" || size != 5 {
		t.Fatalf("unexpected completed file: owner=%d name=%q type=%q size=%d", ownerID, name, contentType, size)
	}
}

func TestUploadEnforcesOwnership(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 2, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 2})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "private.txt", ContentType: "text/plain", SizeBytes: 5}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "private.txt", 5)

	request := httptest.NewRequest(http.MethodHead, location, nil)
	request = request.WithContext(withUser(request.Context(), 2))
	request.Header.Set("Tus-Resumable", "1.0.0")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("expected status %d for another owner, got %d", http.StatusNotFound, response.Code)
	}
}

func TestTusResumeTouchesPendingBatchActivity(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "resume.txt", ContentType: "text/plain", SizeBytes: 2}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "resume.txt", 2)
	assertTouched := func(method string, body *bytes.Reader, offset string) {
		t.Helper()
		if _, err := db.Exec("UPDATE shares SET pending_activity_at = 1 WHERE id = ?", pending.ID); err != nil {
			t.Fatalf("reset pending activity: %v", err)
		}
		request := httptest.NewRequest(method, location, body)
		request.Header.Set("Tus-Resumable", "1.0.0")
		if method == http.MethodPatch {
			request.Header.Set("Upload-Offset", offset)
			request.Header.Set("Content-Type", "application/offset+octet-stream")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK && response.Code != http.StatusNoContent {
			t.Fatalf("unexpected %s status %d: %s", method, response.Code, response.Body.String())
		}
		var activity int64
		if err := db.QueryRow("SELECT pending_activity_at FROM shares WHERE id = ?", pending.ID).Scan(&activity); err != nil {
			t.Fatalf("read pending activity: %v", err)
		}
		if activity <= 1 {
			t.Fatalf("%s did not touch pending activity: %d", method, activity)
		}
	}
	assertTouched(http.MethodHead, bytes.NewReader(nil), "")
	assertTouched(http.MethodPatch, bytes.NewReader([]byte("x")), "0")
}

func TestUploadRejectsFileOutsideManifest(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "first.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, uploads.BasePath, nil)
	request = request.WithContext(withUser(request.Context(), 1))
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Length", "1")
	request.Header.Set("Upload-Metadata", strings.Join([]string{
		metadata("filename", "second.txt"), metadata("filetype", "text/plain"),
		metadata("shareId", pending.ID), metadata("expectedFileId", "not-in-manifest"),
		metadata("uploadAttemptId", "outside-manifest-attempt"),
	}, ","))
	response := httptest.NewRecorder()
	service.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusNotFound, response.Code, response.Body.String())
	}
}

func TestUploadReservesOneTusUploadPerManifestEntry(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "only.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "only.txt", 1)

	request := manifestCreateRequest(pending.ID, pending.ExpectedFiles[0].ID, "only.txt", 1)
	request = request.WithContext(withUser(request.Context(), 1))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("expected duplicate reservation status %d, got %d: %s", http.StatusConflict, response.Code, response.Body.String())
	}
	var reserved sql.NullString
	if err := db.QueryRow("SELECT reserved_attempt_id FROM share_expected_files WHERE id = ?", pending.ExpectedFiles[0].ID).Scan(&reserved); err != nil {
		t.Fatalf("read original reservation: %v", err)
	}
	if !reserved.Valid {
		t.Fatal("rejected duplicate released the original upload reservation")
	}
}

func TestTerminatedUploadReleasesManifestReservation(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "retry.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "retry.txt", 1)
	if _, err := db.Exec("UPDATE shares SET pending_activity_at = 1 WHERE id = ?", pending.ID); err != nil {
		t.Fatalf("reset pending activity: %v", err)
	}

	request := httptest.NewRequest(http.MethodDelete, location, nil)
	request = request.WithContext(withUser(request.Context(), 1))
	request.Header.Set("Tus-Resumable", "1.0.0")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected termination status %d, got %d: %s", http.StatusNoContent, response.Code, response.Body.String())
	}
	var activity int64
	if err := db.QueryRow("SELECT pending_activity_at FROM shares WHERE id = ?", pending.ID).Scan(&activity); err != nil {
		t.Fatalf("read termination activity: %v", err)
	}
	if activity <= 1 {
		t.Fatalf("termination did not touch pending activity: %d", activity)
	}

	createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "retry.txt", 1)
}

func TestCompletedUploadIsUnavailableThroughTus(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "complete.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "complete.txt", 1)
	completeUpload(t, handler, location, "x")

	request := httptest.NewRequest(http.MethodDelete, location, nil)
	request = request.WithContext(withUser(request.Context(), 1))
	request.Header.Set("Tus-Resumable", "1.0.0")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("expected completed upload status %d, got %d", http.StatusNotFound, response.Code)
	}

	active, err := shareService.GetPublic(context.Background(), pendingToken(t, db, pending.ID))
	if err != nil {
		t.Fatalf("get active public share: %v", err)
	}
	if len(active.Files) != 1 {
		t.Fatalf("expected completed file to remain available, got %#v", active.Files)
	}
}

func TestCleanupReconcilesCompletedTusUpload(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "recover.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	location := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "recover.txt", 1)
	completeUpload(t, handler, location, "x")

	if _, err := db.Exec("DELETE FROM files WHERE share_id = ?", pending.ID); err != nil {
		t.Fatalf("remove persisted completion: %v", err)
	}
	if _, err := db.Exec("UPDATE shares SET status = ?, activated_at = NULL WHERE id = ?", shares.StatusPending, pending.ID); err != nil {
		t.Fatalf("restore pending share state: %v", err)
	}

	if err := service.CleanupAbandoned(context.Background()); err != nil {
		t.Fatalf("reconcile completed upload: %v", err)
	}
	active, err := shareService.GetOwner(context.Background(), 1, pending.ID)
	if err != nil {
		t.Fatalf("get reconciled share: %v", err)
	}
	if active.Status != shares.StatusActive || active.CompletedFiles != 1 {
		t.Fatalf("completed upload was not reconciled: %#v", active)
	}
}

func TestShareCleanupRemovesCompletedAndIncompleteTusArtifacts(t *testing.T) {
	root := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'user-1', 'user', 'user@example.com', 'User')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	uploadDirectory := filepath.Join(root, "uploads")
	service, err := uploads.New(uploadDirectory, uploads.Limits{
		MaxFileSize: 10, MaxDropSize: 20, MaxFilesPerDrop: 2, ChunkSize: 5,
	}, time.Hour, shareService)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{
		{Name: "complete.txt", ContentType: "text/plain", SizeBytes: 1},
		{Name: "incomplete.txt", ContentType: "text/plain", SizeBytes: 1},
	})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	handler := authenticatedHandler(service)
	completedLocation := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[0].ID, "complete.txt", 1)
	completeUpload(t, handler, completedLocation, "x")
	incompleteLocation := createManifestUpload(t, handler, 1, pending.ID, pending.ExpectedFiles[1].ID, "incomplete.txt", 1)
	completedID := filepath.Base(completedLocation)
	incompleteID := filepath.Base(incompleteLocation)
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(uploadDirectory, incompleteID), old, old); err != nil {
		t.Fatalf("age incomplete artifact: %v", err)
	}
	resume := httptest.NewRequest(http.MethodHead, incompleteLocation, nil)
	resume = resume.WithContext(withUser(resume.Context(), 1))
	resume.Header.Set("Tus-Resumable", "1.0.0")
	resumeResponse := httptest.NewRecorder()
	handler.ServeHTTP(resumeResponse, resume)
	if resumeResponse.Code != http.StatusOK {
		t.Fatalf("expected resumed upload status %d, got %d", http.StatusOK, resumeResponse.Code)
	}
	if err := service.CleanupAbandoned(context.Background()); err != nil {
		t.Fatalf("sweep live manifest upload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(uploadDirectory, incompleteID)); err != nil {
		t.Fatalf("mtime sweep removed live manifest upload: %v", err)
	}

	if _, err := shareService.QueueOwnerCleanup(context.Background(), 1, pending.ID); err != nil {
		t.Fatalf("queue share cleanup: %v", err)
	}
	head := httptest.NewRequest(http.MethodHead, incompleteLocation, nil)
	head = head.WithContext(withUser(head.Context(), 1))
	head.Header.Set("Tus-Resumable", "1.0.0")
	headResponse := httptest.NewRecorder()
	handler.ServeHTTP(headResponse, head)
	if headResponse.Code != http.StatusNotFound {
		t.Fatalf("expected cleanup-pending upload status %d, got %d", http.StatusNotFound, headResponse.Code)
	}
	if err := service.CleanupAbandoned(context.Background()); err != nil {
		t.Fatalf("abandoned cleanup should leave queued share artifacts to share cleanup: %v", err)
	}
	for _, id := range []string{completedID, incompleteID} {
		for _, suffix := range []string{"", ".info"} {
			if _, err := os.Stat(filepath.Join(uploadDirectory, id+suffix)); err != nil {
				t.Fatalf("expected queued artifact %s%s: %v", id, suffix, err)
			}
		}
	}

	if err := service.CleanupShares(context.Background()); err != nil {
		t.Fatalf("clean queued share: %v", err)
	}
	for _, id := range []string{completedID, incompleteID} {
		for _, suffix := range []string{"", ".info"} {
			if _, err := os.Stat(filepath.Join(uploadDirectory, id+suffix)); !os.IsNotExist(err) {
				t.Fatalf("cleanup retained artifact %s%s: %v", id, suffix, err)
			}
		}
	}
	var sharesRemaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM shares WHERE id = ?", pending.ID).Scan(&sharesRemaining); err != nil {
		t.Fatalf("count remaining shares: %v", err)
	}
	if sharesRemaining != 0 {
		t.Fatalf("cleanup retained share metadata: %d", sharesRemaining)
	}
	if err := service.CleanupShares(context.Background()); err != nil {
		t.Fatalf("repeat cleanup: %v", err)
	}
}

func TestShareCleanupQueuesPendingBatchWithoutTusArtifacts(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "never-started.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	if _, err := db.Exec("UPDATE shares SET pending_activity_at = 1 WHERE id = ?", pending.ID); err != nil {
		t.Fatalf("age pending share: %v", err)
	}
	if err := service.CleanupShares(context.Background()); err != nil {
		t.Fatalf("clean abandoned pending share: %v", err)
	}
	var remaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM shares WHERE id = ?", pending.ID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining pending share: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("abandoned pending share remained: %d", remaining)
	}
}

func TestShareCleanupAutomaticallyFinalizesExpiredShares(t *testing.T) {
	db, service := testDatabaseAndUploadService(t, 1, 10)
	lifecycle := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	expired, err := lifecycle.Create(context.Background(), 1, []shares.FileInput{{Name: "expired.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create expired share: %v", err)
	}
	expected := expired.ExpectedFiles[0]
	if err := lifecycle.ReserveUpload(context.Background(), 1, expired.ID, expected.ID, "expired-attempt", expected.Name, expected.ContentType, expected.SizeBytes); err != nil {
		t.Fatalf("reserve expired upload: %v", err)
	}
	if err := lifecycle.CompleteUpload(context.Background(), 1, expired.ID, expected.ID, shares.CompletedFile{
		ID: "expired-file", AttemptID: "expired-attempt", StorageKey: "expired-storage",
		Name: expected.Name, ContentType: expected.ContentType, SizeBytes: expected.SizeBytes,
	}); err != nil {
		t.Fatalf("complete expired upload: %v", err)
	}
	if _, err := db.Exec("UPDATE shares SET expires_at = ? WHERE id = ?", time.Now().Add(-24*time.Hour).Unix(), expired.ID); err != nil {
		t.Fatalf("expire share: %v", err)
	}

	if err := service.CleanupShares(context.Background()); err != nil {
		t.Fatalf("clean expired share: %v", err)
	}
	var remaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM shares WHERE id = ?", expired.ID).Scan(&remaining); err != nil {
		t.Fatalf("count expired share: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expired share remained after cleanup: %d", remaining)
	}
}

func TestShareCleanupRejectsUnsafeStorageKeysAndRetainsJob(t *testing.T) {
	root := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'user-1', 'user', 'user@example.com', 'User')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	service, err := uploads.New(filepath.Join(root, "uploads"), uploads.Limits{
		MaxFileSize: 10, MaxDropSize: 10, MaxFilesPerDrop: 1, ChunkSize: 5,
	}, time.Hour, shareService)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "file.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES ('unsafe-file', 1, ?, '../sentinel', 'file.txt', 'text/plain', 1)
	`, pending.ID); err != nil {
		t.Fatalf("insert unsafe storage key: %v", err)
	}
	if _, err := shareService.QueueOwnerCleanup(context.Background(), 1, pending.ID); err != nil {
		t.Fatalf("queue share cleanup: %v", err)
	}
	if err := service.CleanupShares(context.Background()); err == nil {
		t.Fatal("expected unsafe storage key cleanup failure")
	}
	var jobs, attempts int
	var notBefore int64
	if err := db.QueryRow(`
		SELECT COUNT(*), COALESCE(MAX(attempt_count), 0), COALESCE(MAX(not_before), 0)
		FROM share_cleanup_jobs WHERE share_id = ?
	`, pending.ID).Scan(&jobs, &attempts, &notBefore); err != nil {
		t.Fatalf("count retained cleanup jobs: %v", err)
	}
	if jobs != 1 || attempts != 1 || notBefore <= time.Now().Unix() {
		t.Fatalf("failed cleanup did not defer retry: jobs=%d attempts=%d not_before=%d", jobs, attempts, notBefore)
	}
}

func TestFailedTusCreationReleasesManifestReservation(t *testing.T) {
	root := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'user-1', 'user', 'user@example.com', 'User')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	uploadDirectory := filepath.Join(root, "uploads")
	service, err := uploads.New(uploadDirectory, uploads.Limits{MaxFileSize: 10, MaxDropSize: 10, MaxFilesPerDrop: 1, ChunkSize: 5}, time.Hour, shareService)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	pending, err := shareService.Create(context.Background(), 1, []shares.FileInput{{Name: "retry.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	if err := os.Chmod(uploadDirectory, 0o500); err != nil {
		t.Fatalf("make upload directory read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(uploadDirectory, 0o700) })

	request := manifestCreateRequest(pending.ID, pending.ExpectedFiles[0].ID, "retry.txt", 1)
	request = request.WithContext(withUser(request.Context(), 1))
	response := httptest.NewRecorder()
	service.ServeHTTP(response, request)
	if response.Code < http.StatusInternalServerError {
		t.Fatalf("expected storage creation failure, got %d: %s", response.Code, response.Body.String())
	}

	var reserved sql.NullString
	if err := db.QueryRow("SELECT reserved_attempt_id FROM share_expected_files WHERE id = ?", pending.ExpectedFiles[0].ID).Scan(&reserved); err != nil {
		t.Fatalf("read reservation: %v", err)
	}
	if reserved.Valid {
		t.Fatalf("failed tus creation left reservation %q", reserved.String)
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
	shareService := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: maxDropSize, MaxFiles: maxFiles})
	service, err := uploads.New(filepath.Join(t.TempDir(), "uploads"), uploads.Limits{
		MaxFileSize:     10,
		MaxDropSize:     maxDropSize,
		MaxFilesPerDrop: maxFiles,
		ChunkSize:       5,
	}, time.Hour, shareService)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	return db, service
}

func testDatabaseAndUploadService(t *testing.T, maxFiles int, maxDropSize int64) (*sql.DB, *uploads.Service) {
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
	lifecycle := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: maxDropSize, MaxFiles: maxFiles})
	service, err := uploads.New(filepath.Join(t.TempDir(), "uploads"), uploads.Limits{
		MaxFileSize:     10,
		MaxDropSize:     maxDropSize,
		MaxFilesPerDrop: maxFiles,
		ChunkSize:       5,
	}, time.Hour, lifecycle)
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

func createManifestUpload(t *testing.T, handler http.Handler, ownerID int64, shareID, expectedFileID, filename string, size int64) string {
	t.Helper()
	request := manifestCreateRequest(shareID, expectedFileID, filename, size)
	request = request.WithContext(withUser(request.Context(), ownerID))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected upload creation status %d, got %d: %s", http.StatusCreated, response.Code, response.Body.String())
	}
	return response.Header().Get("Location")
}

func manifestCreateRequest(shareID, expectedFileID, filename string, size int64) *http.Request {
	request := httptest.NewRequest(http.MethodPost, uploads.BasePath, nil)
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Length", strconv.FormatInt(size, 10))
	request.Header.Set("Upload-Metadata", strings.Join([]string{
		metadata("filename", filename),
		metadata("filetype", "text/plain"),
		metadata("shareId", shareID),
		metadata("expectedFileId", expectedFileID),
		metadata("uploadAttemptId", expectedFileID+"-attempt"),
	}, ","))
	return request
}

func completeUpload(t *testing.T, handler http.Handler, location, contents string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPatch, location, bytes.NewBufferString(contents))
	request.Header.Set("Tus-Resumable", "1.0.0")
	request.Header.Set("Upload-Offset", "0")
	request.Header.Set("Content-Type", "application/offset+octet-stream")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected completed upload status %d, got %d: %s", http.StatusNoContent, response.Code, response.Body.String())
	}
}

func authenticatedHandler(service *uploads.Service) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if _, ok := auth.UserFromContext(request.Context()); !ok {
			request = request.WithContext(withUser(request.Context(), 1))
		}
		service.ServeHTTP(response, request)
	})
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

func pendingToken(t *testing.T, db *sql.DB, shareID string) string {
	t.Helper()
	var token string
	if err := db.QueryRow("SELECT public_token FROM shares WHERE id = ?", shareID).Scan(&token); err != nil {
		t.Fatalf("get share token: %v", err)
	}
	return token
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
