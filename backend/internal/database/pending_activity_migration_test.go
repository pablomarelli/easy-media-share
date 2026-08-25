package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPendingActivityMigrationGrantsExistingBatchesFreshGracePeriod(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatalf("open pre-upgrade database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at INTEGER NOT NULL DEFAULT (unixepoch())
		)
	`); err != nil {
		t.Fatalf("create migration table: %v", err)
	}
	for _, version := range []string{
		"0001_initial.sql",
		"0002_unshared_files.sql",
		"0003_share_batches.sql",
		"0004_upload_reservation_activity.sql",
		"0005_share_cleanup_jobs.sql",
	} {
		if err := applyMigration(ctx, db, version); err != nil {
			t.Fatalf("apply pre-upgrade migration %s: %v", version, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO shares (id, owner_id, public_token, title, status, created_at)
		VALUES ('pending', 1, 'token', 'Files', 'pending', 1)
	`); err != nil {
		t.Fatalf("insert old pending share: %v", err)
	}
	beforeMigration := time.Now().UnixNano()
	if err := applyMigration(ctx, db, "0006_pending_share_activity.sql"); err != nil {
		t.Fatalf("apply pending activity migration: %v", err)
	}
	var activity int64
	if err := db.QueryRowContext(ctx, "SELECT pending_activity_at FROM shares WHERE id = 'pending'").Scan(&activity); err != nil {
		t.Fatalf("read backfilled activity: %v", err)
	}
	if activity < beforeMigration {
		t.Fatalf("migration reused stale creation activity: %d < %d", activity, beforeMigration)
	}
	var indexSQL string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'shares_pending_activity_idx'`).Scan(&indexSQL); err != nil {
		t.Fatalf("read pending activity index: %v", err)
	}
	if !strings.Contains(indexSQL, "status = 'pending' AND deleted_at IS NULL") {
		t.Fatalf("pending activity index is not scoped to live pending shares: %s", indexSQL)
	}
}
