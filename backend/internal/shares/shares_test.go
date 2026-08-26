package shares_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
)

func TestShareActivatesOnlyAfterEveryExpectedFileCompletes(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})

	pending, err := service.Create(context.Background(), 1, []shares.FileInput{
		{Name: "first.txt", ContentType: "text/plain", SizeBytes: 5},
		{Name: "second.txt", ContentType: "text/plain", SizeBytes: 6},
	})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	if pending.Status != shares.StatusPending || pending.PublicPath != "" || len(pending.ExpectedFiles) != 2 {
		t.Fatalf("unexpected pending share: %#v", pending)
	}

	if err := service.ReserveUpload(context.Background(), 1, pending.ID, pending.ExpectedFiles[0].ID, "upload-1", "first.txt", "text/plain", 5); err != nil {
		t.Fatalf("reserve first upload: %v", err)
	}
	err = service.CompleteUpload(context.Background(), 1, pending.ID, pending.ExpectedFiles[0].ID, shares.CompletedFile{
		ID: "upload-1", AttemptID: "upload-1", StorageKey: "upload-1", Name: "first.txt", ContentType: "text/plain", SizeBytes: 5,
	})
	if err != nil {
		t.Fatalf("complete first upload: %v", err)
	}
	partiallyComplete, err := service.GetOwner(context.Background(), 1, pending.ID)
	if err != nil {
		t.Fatalf("get partially complete share: %v", err)
	}
	if partiallyComplete.Status != shares.StatusPending || partiallyComplete.CompletedFiles != 1 || partiallyComplete.PublicPath != "" {
		t.Fatalf("share published before the batch completed: %#v", partiallyComplete)
	}

	if err := service.ReserveUpload(context.Background(), 1, pending.ID, pending.ExpectedFiles[1].ID, "upload-2", "second.txt", "text/plain", 6); err != nil {
		t.Fatalf("reserve second upload: %v", err)
	}
	err = service.CompleteUpload(context.Background(), 1, pending.ID, pending.ExpectedFiles[1].ID, shares.CompletedFile{
		ID: "upload-2", AttemptID: "upload-2", StorageKey: "upload-2", Name: "second.txt", ContentType: "text/plain", SizeBytes: 6,
	})
	if err != nil {
		t.Fatalf("complete second upload: %v", err)
	}
	active, err := service.GetOwner(context.Background(), 1, pending.ID)
	if err != nil {
		t.Fatalf("get active share: %v", err)
	}
	if active.Status != shares.StatusActive || active.CompletedFiles != 2 || active.PublicPath == "" {
		t.Fatalf("share did not publish after the batch completed: %#v", active)
	}

	public, err := service.GetPublic(context.Background(), active.PublicToken)
	if err != nil {
		t.Fatalf("get active public share: %v", err)
	}
	if len(public.Files) != 2 || public.Files[0].Name != "first.txt" || public.Files[1].Name != "second.txt" {
		t.Fatalf("unexpected public files: %#v", public.Files)
	}

	if err := service.CompleteUpload(context.Background(), 1, pending.ID, pending.ExpectedFiles[1].ID, shares.CompletedFile{
		ID: "upload-2", AttemptID: "upload-2", StorageKey: "upload-2", Name: "second.txt", ContentType: "text/plain", SizeBytes: 6,
	}); err != nil {
		t.Fatalf("repeat completion should be idempotent: %v", err)
	}
	var fileCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM files WHERE share_id = ?", pending.ID).Scan(&fileCount); err != nil {
		t.Fatalf("count attached files: %v", err)
	}
	if fileCount != 2 {
		t.Fatalf("expected two attached files after repeated completion, got %d", fileCount)
	}
}

func TestAnotherOwnerCannotReadOrCompleteShare(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "private.txt", SizeBytes: 5}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}

	if _, err := service.GetOwner(context.Background(), 2, pending.ID); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed not found for another owner, got %v", err)
	}
	err = service.ReserveUpload(context.Background(), 2, pending.ID, pending.ExpectedFiles[0].ID, "stolen", "private.txt", "application/octet-stream", 5)
	if !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed not found reserving another owner's share, got %v", err)
	}
}

func TestPublicFileLookupRequiresActiveMatchingShare(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	active := createActiveShare(t, service, 1, "public.txt", "public-storage", 5)
	createActiveShare(t, service, 2, "other.txt", "other-storage", 5)

	file, err := service.GetPublicFile(context.Background(), active.PublicToken, "public-storage")
	if err != nil {
		t.Fatalf("get public file: %v", err)
	}
	if file.Name != "public.txt" || file.StorageKey != "public-storage" || file.SizeBytes != 5 {
		t.Fatalf("unexpected public file: %#v", file)
	}
	if _, err := service.GetPublicFile(context.Background(), active.PublicToken, "other-storage"); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected mismatched share file to be hidden, got %v", err)
	}

	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "pending.txt", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	var pendingToken string
	if err := db.QueryRow("SELECT public_token FROM shares WHERE id = ?", pending.ID).Scan(&pendingToken); err != nil {
		t.Fatalf("get pending token: %v", err)
	}
	if _, err := service.GetPublicFile(context.Background(), pendingToken, pending.ExpectedFiles[0].ID); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected pending file to be hidden, got %v", err)
	}

	files, err := service.GetPublicDownloads(context.Background(), active.PublicToken)
	if err != nil {
		t.Fatalf("list public downloads: %v", err)
	}
	if len(files) != 1 || files[0].ID != "public-storage" {
		t.Fatalf("unexpected public downloads: %#v", files)
	}
	if _, err := service.GetPublicDownloads(context.Background(), pendingToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected pending downloads to be hidden, got %v", err)
	}
}

func TestExistingNonExpiringShareRemainsReadable(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	if _, err := db.Exec(`
		INSERT INTO shares (id, owner_id, public_token, title, status, expires_at)
		VALUES ('existing', 1, 'existing-token', 'Existing share', 'active', NULL)
	`); err != nil {
		t.Fatalf("insert existing share: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES ('existing-file', 1, 'existing', 'existing-file', 'existing.txt', 'text/plain', 8)
	`); err != nil {
		t.Fatalf("insert existing file: %v", err)
	}

	owner, err := service.GetOwner(context.Background(), 1, "existing")
	if err != nil {
		t.Fatalf("get existing owner share: %v", err)
	}
	if owner.ExpiresAt != nil || owner.PublicPath == "" || owner.CompletedFiles != 1 || len(owner.ExpectedFiles) != 1 || owner.ExpectedFiles[0].Name != "existing.txt" {
		t.Fatalf("unexpected existing owner share: %#v", owner)
	}
	listed, err := service.ListOwner(context.Background(), 1, "")
	if err != nil {
		t.Fatalf("list existing owner share: %v", err)
	}
	if len(listed) != 1 || listed[0].ExpectedFiles != 1 || listed[0].CompletedFiles != 1 {
		t.Fatalf("unexpected existing owner summary: %#v", listed)
	}
	public, err := service.GetPublic(context.Background(), "existing-token")
	if err != nil {
		t.Fatalf("get existing public share: %v", err)
	}
	if public.ExpiresAt != nil {
		t.Fatalf("expected non-expiring public share, got %#v", public.ExpiresAt)
	}
	if len(public.Files) != 1 || public.Files[0].Name != "existing.txt" {
		t.Fatalf("expected existing attached file, got %#v", public.Files)
	}
}

func TestOnlyMissingStaleUploadReservationsAreReleased(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	pending, err := service.Create(context.Background(), 1, []shares.FileInput{
		{Name: "present.txt", SizeBytes: 1},
		{Name: "missing.txt", SizeBytes: 1},
	})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	for index, attemptID := range []string{"present-attempt", "missing-attempt"} {
		file := pending.ExpectedFiles[index]
		if err := service.ReserveUpload(context.Background(), 1, pending.ID, file.ID, attemptID, file.Name, file.ContentType, file.SizeBytes); err != nil {
			t.Fatalf("reserve upload: %v", err)
		}
	}
	if _, err := db.Exec("UPDATE share_expected_files SET reserved_at = 1 WHERE share_id = ?", pending.ID); err != nil {
		t.Fatalf("age reservations: %v", err)
	}

	if err := service.ReleaseOrphanedUploads(context.Background(), time.Now(), map[string]struct{}{"present-attempt": {}}); err != nil {
		t.Fatalf("release orphaned uploads: %v", err)
	}
	rows, err := db.Query("SELECT original_name, reserved_attempt_id FROM share_expected_files WHERE share_id = ? ORDER BY position", pending.ID)
	if err != nil {
		t.Fatalf("read reservations: %v", err)
	}
	defer rows.Close()
	reservations := make(map[string]sql.NullString)
	for rows.Next() {
		var name string
		var attempt sql.NullString
		if err := rows.Scan(&name, &attempt); err != nil {
			t.Fatalf("scan reservation: %v", err)
		}
		reservations[name] = attempt
	}
	if !reservations["present.txt"].Valid || reservations["missing.txt"].Valid {
		t.Fatalf("unexpected reservations after cleanup: %#v", reservations)
	}
}

func TestOwnerSharesAreNewestFirstWithEffectiveStatusFilters(t *testing.T) {
	db := openDatabase(t)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	now := time.Now().Unix()
	for _, share := range []struct {
		id, token, status string
		ownerID           int64
		expiresAt         int64
		createdAt         int64
	}{
		{id: "pending", token: "pending-token", status: shares.StatusPending, ownerID: 1, expiresAt: now + 3600, createdAt: 100},
		{id: "active", token: "active-token", status: shares.StatusActive, ownerID: 1, expiresAt: now + 3600, createdAt: 200},
		{id: "expired", token: "expired-token", status: shares.StatusActive, ownerID: 1, expiresAt: 1, createdAt: 300},
		{id: "other", token: "other-token", status: shares.StatusActive, ownerID: 2, expiresAt: now + 3600, createdAt: 400},
		{id: "same-old", token: "same-old-token", status: shares.StatusActive, ownerID: 1, expiresAt: now + 3600, createdAt: 400},
		{id: "same-new", token: "same-new-token", status: shares.StatusActive, ownerID: 1, expiresAt: now + 3600, createdAt: 400},
	} {
		if _, err := db.Exec(`
			INSERT INTO shares (id, owner_id, public_token, title, status, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`, share.id, share.ownerID, share.token, share.id, share.status, share.expiresAt, share.createdAt); err != nil {
			t.Fatalf("insert share: %v", err)
		}
	}

	all, err := service.ListOwner(context.Background(), 1, "")
	if err != nil {
		t.Fatalf("list owner shares: %v", err)
	}
	if len(all) != 5 || all[0].ID != "same-new" || all[1].ID != "same-old" || all[2].ID != "expired" || all[2].Status != shares.StatusExpired || all[2].PublicPath != "" || all[3].ID != "active" || all[3].PublicPath == "" || all[4].ID != "pending" {
		t.Fatalf("unexpected owner shares: %#v", all)
	}
	active, err := service.ListOwner(context.Background(), 1, shares.StatusActive)
	if err != nil {
		t.Fatalf("filter active shares: %v", err)
	}
	if len(active) != 3 || active[0].ID != "same-new" || active[1].ID != "same-old" || active[2].ID != "active" {
		t.Fatalf("unexpected active shares: %#v", active)
	}
	expired, err := service.GetOwner(context.Background(), 1, "expired")
	if err != nil {
		t.Fatalf("get expired owner share: %v", err)
	}
	if expired.Status != shares.StatusExpired || expired.PublicPath != "" {
		t.Fatalf("expired owner share exposed active access: %#v", expired)
	}
	if _, err := service.ListOwner(context.Background(), 1, "unknown"); !errors.Is(err, shares.ErrInvalid) {
		t.Fatalf("expected invalid status filter, got %v", err)
	}
}

func TestExpiredShareCanBeEditedAndRestoredWithinGrace(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	if _, err := db.Exec(`
		INSERT INTO shares (id, owner_id, public_token, title, message, status, expires_at)
		VALUES ('expired-edit', 1, 'same-token', 'Old title', '', 'active', ?)
	`, now.Add(-time.Hour).Unix()); err != nil {
		t.Fatalf("insert expired share: %v", err)
	}

	title := "Updated title"
	message := "A plain-text message."
	edited, err := service.UpdateOwner(context.Background(), 1, "expired-edit", shares.ShareUpdate{Title: &title, Message: &message})
	if err != nil {
		t.Fatalf("edit expired share: %v", err)
	}
	if edited.Status != shares.StatusExpired || edited.PublicPath != "" || edited.Title != title || edited.Message != message {
		t.Fatalf("title-only update changed expired access: %#v", edited)
	}

	restored, err := service.UpdateOwner(context.Background(), 1, "expired-edit", shares.ShareUpdate{
		ExpiresAt: shares.ExpirationUpdate{Set: true},
	})
	if err != nil {
		t.Fatalf("restore expired share: %v", err)
	}
	if restored.Status != shares.StatusActive || restored.ExpiresAt != nil || restored.PublicToken != "same-token" || restored.PublicPath == "" {
		t.Fatalf("expired share was not restored with the same token: %#v", restored)
	}
}

func TestExpiredSharePublicAccessCanBeRestoredBeforeGraceEnds(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	active := createActiveShare(t, service, 1, "file.txt", "stored-file", 4)
	originalExpiration := *active.ExpiresAt

	now = time.Unix(originalExpiration, 0)
	if _, err := service.GetPublic(context.Background(), active.PublicToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected public page to expire at its deadline, got %v", err)
	}
	if _, err := service.GetPublicFile(context.Background(), active.PublicToken, "stored-file"); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected public file to expire at its deadline, got %v", err)
	}
	if _, err := service.GetPublicDownloads(context.Background(), active.PublicToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected public ZIP to expire at its deadline, got %v", err)
	}

	now = time.Unix(originalExpiration+24*60*60-1, 0)
	future := now.Add(time.Hour).Unix()
	restored, err := service.UpdateOwner(context.Background(), 1, active.ID, shares.ShareUpdate{
		ExpiresAt: shares.ExpirationUpdate{Set: true, Value: &future},
	})
	if err != nil {
		t.Fatalf("restore immediately before grace ends: %v", err)
	}
	if restored.Status != shares.StatusActive || restored.PublicToken != active.PublicToken || restored.ExpiresAt == nil || *restored.ExpiresAt != future {
		t.Fatalf("unexpected restored share: %#v", restored)
	}
	if _, err := service.GetPublic(context.Background(), active.PublicToken); err != nil {
		t.Fatalf("load restored public page: %v", err)
	}
	if _, err := service.GetPublicFile(context.Background(), active.PublicToken, "stored-file"); err != nil {
		t.Fatalf("load restored public file: %v", err)
	}
	if _, err := service.GetPublicDownloads(context.Background(), active.PublicToken); err != nil {
		t.Fatalf("load restored public ZIP: %v", err)
	}
}

func TestShareCannotBeRestoredAfterGrace(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	if _, err := db.Exec(`
		INSERT INTO shares (id, owner_id, public_token, title, status, expires_at)
		VALUES ('grace-elapsed', 1, 'elapsed-token', 'Expired', 'active', ?)
	`, now.Add(-24*time.Hour).Unix()); err != nil {
		t.Fatalf("insert expired share: %v", err)
	}
	future := now.Add(time.Hour).Unix()
	_, err := service.UpdateOwner(context.Background(), 1, "grace-elapsed", shares.ShareUpdate{
		ExpiresAt: shares.ExpirationUpdate{Set: true, Value: &future},
	})
	if !errors.Is(err, shares.ErrConflict) {
		t.Fatalf("expected elapsed grace conflict, got %v", err)
	}
	stolenTitle := "Stolen"
	if _, err := service.UpdateOwner(context.Background(), 2, "grace-elapsed", shares.ShareUpdate{Title: &stolenTitle}); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed ownership failure, got %v", err)
	}
}

func TestExpiredSharesQueueForCleanupAtGraceDeadline(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 26, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	dueActive := createActiveShare(t, service, 1, "active.txt", "active-storage", 4)
	dueRevoked := createActiveShare(t, service, 1, "revoked.txt", "revoked-storage", 4)
	withinGrace := createActiveShare(t, service, 1, "restorable.txt", "restorable-storage", 4)
	noExpiration := createActiveShare(t, service, 1, "retained.txt", "retained-storage", 4)
	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "pending.txt", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	if _, err := db.Exec(`
		UPDATE shares SET expires_at = CASE id
			WHEN ? THEN ? WHEN ? THEN ? WHEN ? THEN ? WHEN ? THEN NULL WHEN ? THEN ? END,
			status = CASE WHEN id = ? THEN ? ELSE status END
		WHERE id IN (?, ?, ?, ?, ?)
	`,
		dueActive.ID, now.Add(-24*time.Hour).Unix(),
		dueRevoked.ID, now.Add(-25*time.Hour).Unix(),
		withinGrace.ID, now.Add(-24*time.Hour+time.Second).Unix(),
		noExpiration.ID,
		pending.ID, now.Add(-48*time.Hour).Unix(),
		dueRevoked.ID, shares.StatusRevoked,
		dueActive.ID, dueRevoked.ID, withinGrace.ID, noExpiration.ID, pending.ID,
	); err != nil {
		t.Fatalf("age shares: %v", err)
	}

	queued, err := service.QueueExpired(context.Background(), 24*time.Hour)
	if err != nil || queued != 2 {
		t.Fatalf("queue expired shares: %d, %v", queued, err)
	}
	for _, shareID := range []string{dueActive.ID, dueRevoked.ID} {
		owner, err := service.GetOwner(context.Background(), 1, shareID)
		if err != nil || owner.Status != shares.StatusCleanupPending {
			t.Fatalf("unexpected queued owner %s: %#v, %v", shareID, owner, err)
		}
		var reason string
		if err := db.QueryRow("SELECT reason FROM share_cleanup_jobs WHERE share_id = ?", shareID).Scan(&reason); err != nil || reason != "expired" {
			t.Fatalf("unexpected cleanup reason for %s: %q, %v", shareID, reason, err)
		}
	}
	for _, shareID := range []string{withinGrace.ID, noExpiration.ID, pending.ID} {
		var status string
		if err := db.QueryRow("SELECT status FROM shares WHERE id = ?", shareID).Scan(&status); err != nil || status == shares.StatusCleanupPending {
			t.Fatalf("share %s queued before eligible: %q, %v", shareID, status, err)
		}
	}
	if queued, err := service.QueueExpired(context.Background(), 24*time.Hour); err != nil || queued != 0 {
		t.Fatalf("repeat expired queue: %d, %v", queued, err)
	}
}

func TestExpiredShareQueueIsBounded(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 26, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{}, shares.WithClock(func() time.Time { return now }))
	for index := range 101 {
		if _, err := db.Exec(`
			INSERT INTO shares (id, owner_id, public_token, title, status, expires_at)
			VALUES (?, 1, ?, 'Expired', ?, ?)
		`, fmt.Sprintf("expired-%03d", index), fmt.Sprintf("token-%03d", index), shares.StatusActive, now.Add(-24*time.Hour).Unix()); err != nil {
			t.Fatalf("insert expired share %d: %v", index, err)
		}
	}

	queued, err := service.QueueExpired(context.Background(), 24*time.Hour)
	if err != nil || queued != 100 {
		t.Fatalf("queue first expired page: %d, %v", queued, err)
	}
	queued, err = service.QueueExpired(context.Background(), 24*time.Hour)
	if err != nil || queued != 1 {
		t.Fatalf("queue second expired page: %d, %v", queued, err)
	}
}

func TestOwnerCanRotateAnActiveShareToken(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 25, 12, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	active := createActiveShare(t, service, 1, "file.txt", "rotated-file", 4)
	oldToken := active.PublicToken

	rotated, err := service.RotateOwnerToken(context.Background(), 1, active.ID)
	if err != nil {
		t.Fatalf("rotate active share token: %v", err)
	}
	if rotated.PublicToken == "" || rotated.PublicToken == oldToken || rotated.PublicPath != "/s/"+rotated.PublicToken {
		t.Fatalf("unexpected rotated link: %#v", rotated)
	}
	if _, err := service.GetPublic(context.Background(), oldToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected old public page token to be invalid, got %v", err)
	}
	if _, err := service.GetPublicFile(context.Background(), oldToken, "rotated-file"); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected old public file token to be invalid, got %v", err)
	}
	if _, err := service.GetPublicDownloads(context.Background(), oldToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected old public ZIP token to be invalid, got %v", err)
	}
	public, err := service.GetPublic(context.Background(), rotated.PublicToken)
	if err != nil || len(public.Files) != 1 || public.Files[0].Name != "file.txt" {
		t.Fatalf("load rotated public share: %#v, %v", public, err)
	}
	owner, err := service.GetOwner(context.Background(), 1, active.ID)
	if err != nil {
		t.Fatalf("load owner after rotation: %v", err)
	}
	if owner.PublicToken != rotated.PublicToken || owner.ID != active.ID || owner.ExpiresAt == nil || *owner.ExpiresAt != *active.ExpiresAt || owner.CompletedFiles != active.CompletedFiles || len(owner.ExpectedFiles) != len(active.ExpectedFiles) {
		t.Fatalf("rotation changed owner share data: %#v", owner)
	}
	if _, err := service.RotateOwnerToken(context.Background(), 2, active.ID); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed rotation ownership failure, got %v", err)
	}

	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "pending.txt", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	if _, err := service.RotateOwnerToken(context.Background(), 1, pending.ID); !errors.Is(err, shares.ErrConflict) {
		t.Fatalf("expected pending rotation conflict, got %v", err)
	}
	now = time.Unix(*active.ExpiresAt, 0)
	if _, err := service.RotateOwnerToken(context.Background(), 1, active.ID); !errors.Is(err, shares.ErrConflict) {
		t.Fatalf("expected expired rotation conflict, got %v", err)
	}
}

func TestOwnerCanRevokeAndReactivateShareAccess(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 25, 15, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	active := createActiveShare(t, service, 1, "file.txt", "revoked-file", 4)

	revoked, err := service.SetOwnerAccess(context.Background(), 1, active.ID, shares.StatusRevoked)
	if err != nil {
		t.Fatalf("revoke active share: %v", err)
	}
	if revoked.Status != shares.StatusRevoked || revoked.PublicToken != "" || revoked.PublicPath != "" {
		t.Fatalf("unexpected revoked access: %#v", revoked)
	}
	owner, err := service.GetOwner(context.Background(), 1, active.ID)
	if err != nil || owner.Status != shares.StatusRevoked || owner.PublicPath != "" || owner.ExpiresAt == nil || *owner.ExpiresAt != *active.ExpiresAt {
		t.Fatalf("unexpected revoked owner share: %#v, %v", owner, err)
	}
	if _, err := service.GetPublic(context.Background(), active.PublicToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected revoked public page to be hidden, got %v", err)
	}
	if _, err := service.GetPublicFile(context.Background(), active.PublicToken, "revoked-file"); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected revoked public file to be hidden, got %v", err)
	}
	if _, err := service.GetPublicDownloads(context.Background(), active.PublicToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected revoked public ZIP to be hidden, got %v", err)
	}
	if _, err := service.SetOwnerAccess(context.Background(), 1, active.ID, shares.StatusRevoked); err != nil {
		t.Fatalf("repeat revocation: %v", err)
	}

	reactivated, err := service.SetOwnerAccess(context.Background(), 1, active.ID, shares.StatusActive)
	if err != nil {
		t.Fatalf("reactivate revoked share: %v", err)
	}
	if reactivated.Status != shares.StatusActive || reactivated.PublicToken != active.PublicToken || reactivated.PublicPath != active.PublicPath {
		t.Fatalf("unexpected reactivated access: %#v", reactivated)
	}
	if _, err := service.GetPublic(context.Background(), active.PublicToken); err != nil {
		t.Fatalf("load reactivated public share: %v", err)
	}
	if _, err := service.SetOwnerAccess(context.Background(), 2, active.ID, shares.StatusRevoked); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed access ownership failure, got %v", err)
	}

	if _, err := service.SetOwnerAccess(context.Background(), 1, active.ID, shares.StatusRevoked); err != nil {
		t.Fatalf("revoke before expiration: %v", err)
	}
	now = time.Unix(*active.ExpiresAt, 0)
	expired, err := service.GetOwner(context.Background(), 1, active.ID)
	if err != nil || expired.Status != shares.StatusExpired {
		t.Fatalf("expected revoked share to expire: %#v, %v", expired, err)
	}
	listed, err := service.ListOwner(context.Background(), 1, shares.StatusExpired)
	if err != nil || len(listed) != 1 || listed[0].ID != active.ID {
		t.Fatalf("expected revoked share in expired filter: %#v, %v", listed, err)
	}
	if _, err := service.SetOwnerAccess(context.Background(), 1, active.ID, shares.StatusActive); !errors.Is(err, shares.ErrConflict) {
		t.Fatalf("expected expired reactivation conflict, got %v", err)
	}
	future := now.Add(time.Hour).Unix()
	restored, err := service.UpdateOwner(context.Background(), 1, active.ID, shares.ShareUpdate{
		ExpiresAt: shares.ExpirationUpdate{Set: true, Value: &future},
	})
	if err != nil || restored.Status != shares.StatusActive || restored.PublicToken != active.PublicToken {
		t.Fatalf("restore expired revoked share: %#v, %v", restored, err)
	}
}

func TestOwnerCleanupIsDurableAndFinalizesMetadata(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 25, 17, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2}, shares.WithClock(func() time.Time { return now }))
	active := createActiveShare(t, service, 1, "file.txt", "cleanup-attempt", 4)

	cleanup, err := service.QueueOwnerCleanup(context.Background(), 1, active.ID)
	if err != nil {
		t.Fatalf("queue owner cleanup: %v", err)
	}
	if cleanup.ID != active.ID || cleanup.Status != shares.StatusCleanupPending {
		t.Fatalf("unexpected cleanup response: %#v", cleanup)
	}
	if _, err := service.QueueOwnerCleanup(context.Background(), 1, active.ID); err != nil {
		t.Fatalf("repeat owner cleanup: %v", err)
	}
	if _, err := service.QueueOwnerCleanup(context.Background(), 2, active.ID); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected concealed cleanup ownership failure, got %v", err)
	}
	owner, err := service.GetOwner(context.Background(), 1, active.ID)
	if err != nil || owner.Status != shares.StatusCleanupPending || owner.PublicPath != "" {
		t.Fatalf("unexpected cleanup-pending owner share: %#v, %v", owner, err)
	}
	listed, err := service.ListOwner(context.Background(), 1, shares.StatusCleanupPending)
	if err != nil || len(listed) != 1 || listed[0].ID != active.ID {
		t.Fatalf("unexpected cleanup-pending list: %#v, %v", listed, err)
	}
	if _, err := service.GetPublic(context.Background(), active.PublicToken); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected cleanup-pending public denial, got %v", err)
	}
	jobs, err := service.DueCleanupJobs(context.Background(), now)
	if err != nil || len(jobs) != 1 || jobs[0].ShareID != active.ID || len(jobs[0].StorageKeys) != 1 || jobs[0].StorageKeys[0] != "cleanup-attempt" || len(jobs[0].AttemptIDs) != 1 {
		t.Fatalf("unexpected cleanup jobs: %#v, %v", jobs, err)
	}
	if err := service.FinalizeCleanup(context.Background(), active.ID); err != nil {
		t.Fatalf("finalize cleanup: %v", err)
	}
	if _, err := service.GetOwner(context.Background(), 1, active.ID); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("expected finalized share removal, got %v", err)
	}
	listed, err = service.ListOwner(context.Background(), 1, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("finalized share remained in owner list: %#v, %v", listed, err)
	}
	var files, jobsRemaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM files WHERE share_id = ?", active.ID).Scan(&files); err != nil {
		t.Fatalf("count remaining files: %v", err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM share_cleanup_jobs WHERE share_id = ?", active.ID).Scan(&jobsRemaining); err != nil {
		t.Fatalf("count remaining cleanup jobs: %v", err)
	}
	if files != 0 || jobsRemaining != 0 {
		t.Fatalf("cleanup metadata remained: files=%d jobs=%d", files, jobsRemaining)
	}
}

func TestPendingActivityDefersAbandonedBatchCleanup(t *testing.T) {
	db := openDatabase(t)
	now := time.Date(2026, time.August, 25, 18, 0, 0, 0, time.UTC)
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 10, MaxFiles: 1}, shares.WithClock(func() time.Time { return now }))
	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "file.txt", ContentType: "text/plain", SizeBytes: 2}})
	if err != nil {
		t.Fatalf("create pending share: %v", err)
	}
	var activity int64
	if err := db.QueryRow("SELECT pending_activity_at FROM shares WHERE id = ?", pending.ID).Scan(&activity); err != nil {
		t.Fatalf("read initial activity: %v", err)
	}
	if activity != now.UnixNano() {
		t.Fatalf("unexpected initial activity %d, want %d", activity, now.UnixNano())
	}

	now = now.Add(time.Hour)
	expected := pending.ExpectedFiles[0]
	if err := service.ReserveUpload(context.Background(), 1, pending.ID, expected.ID, "attempt", expected.Name, expected.ContentType, expected.SizeBytes); err != nil {
		t.Fatalf("reserve upload: %v", err)
	}
	now = now.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
	queued, err := service.QueueAbandonedPending(context.Background(), 24*time.Hour)
	if err != nil || queued != 0 {
		t.Fatalf("queued active pending share before deadline: %d, %v", queued, err)
	}
	if err := service.TouchUploadActivity(context.Background(), 1, pending.ID, expected.ID, "attempt"); err != nil {
		t.Fatalf("touch resumed upload: %v", err)
	}
	now = now.Add(24*time.Hour - time.Second)
	queued, err = service.QueueAbandonedPending(context.Background(), 24*time.Hour)
	if err != nil || queued != 0 {
		t.Fatalf("queued resumed share before reset deadline: %d, %v", queued, err)
	}
	now = now.Add(time.Second)
	queued, err = service.QueueAbandonedPending(context.Background(), 24*time.Hour)
	if err != nil || queued != 1 {
		t.Fatalf("expected share cleanup at inactivity deadline: %d, %v", queued, err)
	}
	owner, err := service.GetOwner(context.Background(), 1, pending.ID)
	if err != nil || owner.Status != shares.StatusCleanupPending {
		t.Fatalf("unexpected abandoned owner state: %#v, %v", owner, err)
	}
	var reason string
	if err := db.QueryRow("SELECT reason FROM share_cleanup_jobs WHERE share_id = ?", pending.ID).Scan(&reason); err != nil {
		t.Fatalf("read abandoned cleanup job: %v", err)
	}
	if reason != "abandoned_pending" {
		t.Fatalf("unexpected abandoned cleanup reason %q", reason)
	}
	if err := service.TouchUploadActivity(context.Background(), 1, pending.ID, expected.ID, "attempt"); !errors.Is(err, shares.ErrNotFound) {
		t.Fatalf("cleanup-pending share accepted activity: %v", err)
	}
}

func openDatabase(t *testing.T) *sql.DB {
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
	return db
}

func createActiveShare(t *testing.T, service *shares.Service, ownerID int64, name, storageKey string, size int64) shares.OwnerShare {
	t.Helper()
	pending, err := service.Create(context.Background(), ownerID, []shares.FileInput{{Name: name, ContentType: "text/plain", SizeBytes: size}})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	expected := pending.ExpectedFiles[0]
	if err := service.ReserveUpload(context.Background(), ownerID, pending.ID, expected.ID, storageKey, name, "text/plain", size); err != nil {
		t.Fatalf("reserve upload: %v", err)
	}
	if err := service.CompleteUpload(context.Background(), ownerID, pending.ID, expected.ID, shares.CompletedFile{
		ID: storageKey, AttemptID: storageKey, StorageKey: storageKey, Name: name, ContentType: "text/plain", SizeBytes: size,
	}); err != nil {
		t.Fatalf("complete upload: %v", err)
	}
	active, err := service.GetOwner(context.Background(), ownerID, pending.ID)
	if err != nil {
		t.Fatalf("get active share: %v", err)
	}
	return active
}
