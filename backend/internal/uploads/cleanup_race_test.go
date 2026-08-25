package uploads

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
)

func TestShareCleanupBarrierHonorsCancellation(t *testing.T) {
	service := &Service{cleanupBarrier: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := service.cleanupShare(ctx, shares.CleanupJob{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled cleanup barrier, got %v", err)
	}
}

func TestShareCleanupWaitsForTusCreationBeforeRemovingArtifacts(t *testing.T) {
	root := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	lifecycle := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1})
	uploadDirectory := filepath.Join(root, "uploads")
	service, err := New(uploadDirectory, Limits{
		MaxFileSize: 10, MaxDropSize: 10, MaxFilesPerDrop: 1, ChunkSize: 5,
	}, time.Hour, lifecycle)
	if err != nil {
		t.Fatalf("create upload service: %v", err)
	}
	pending, err := lifecycle.Create(context.Background(), 1, []shares.FileInput{{
		Name: "late.txt", ContentType: "text/plain", SizeBytes: 1,
	}})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	expected := pending.ExpectedFiles[0]
	const attemptID = "late-attempt"

	if err := service.acquireCleanupBarrier(context.Background()); err != nil {
		t.Fatalf("acquire creation barrier: %v", err)
	}
	if err := lifecycle.ReserveUpload(context.Background(), 1, pending.ID, expected.ID, attemptID, expected.Name, expected.ContentType, expected.SizeBytes); err != nil {
		service.releaseCleanupBarrier()
		t.Fatalf("reserve upload: %v", err)
	}
	if _, err := lifecycle.QueueOwnerCleanup(context.Background(), 1, pending.ID); err != nil {
		service.releaseCleanupBarrier()
		t.Fatalf("queue cleanup: %v", err)
	}
	jobs, err := lifecycle.DueCleanupJobs(context.Background(), time.Now())
	if err != nil || len(jobs) != 1 {
		service.releaseCleanupBarrier()
		t.Fatalf("load cleanup job: %#v, %v", jobs, err)
	}
	done := make(chan error, 1)
	go func() {
		done <- service.cleanupShare(context.Background(), jobs[0])
	}()
	select {
	case err := <-done:
		service.releaseCleanupBarrier()
		t.Fatalf("cleanup passed an in-flight creation barrier: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	uploadID := uploadIDFor(attemptID)
	for _, suffix := range []string{"", ".info"} {
		if err := os.WriteFile(filepath.Join(uploadDirectory, uploadID+suffix), []byte("late"), 0o600); err != nil {
			service.releaseCleanupBarrier()
			t.Fatalf("create late artifact: %v", err)
		}
	}
	service.releaseCleanupBarrier()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("clean late artifacts: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cleanup did not resume after tus creation")
	}
	for _, suffix := range []string{"", ".info"} {
		if _, err := os.Stat(filepath.Join(uploadDirectory, uploadID+suffix)); !os.IsNotExist(err) {
			t.Fatalf("late artifact remained after cleanup: %s%s", uploadID, suffix)
		}
	}
	var remaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM shares WHERE id = ?", pending.ID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining share metadata: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("cleanup retained share metadata: %d", remaining)
	}
}
