package database_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/database"
)

func TestOpenAppliesMigrationsIdempotently(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "app.db")
	for range 2 {
		db, err := database.Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open database: %v", err)
		}

		var migrations int
		if err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&migrations); err != nil {
			t.Fatalf("count migrations: %v", err)
		}
		if migrations != 7 {
			t.Fatalf("expected 7 migrations, got %d", migrations)
		}

		var status string
		if err := db.QueryRow(`
			SELECT type
			FROM pragma_table_info('shares')
			WHERE name = 'status'
		`).Scan(&status); err != nil {
			t.Fatalf("find shares status column: %v", err)
		}
		if status != "TEXT" {
			t.Fatalf("expected shares status to be TEXT, got %q", status)
		}

		var manifestTable string
		if err := db.QueryRow(`
			SELECT name FROM sqlite_master
			WHERE type = 'table' AND name = 'share_expected_files'
		`).Scan(&manifestTable); err != nil {
			t.Fatalf("find expected-file manifest table: %v", err)
		}
		var cleanupTable string
		if err := db.QueryRow(`
			SELECT name FROM sqlite_master
			WHERE type = 'table' AND name = 'share_cleanup_jobs'
		`).Scan(&cleanupTable); err != nil {
			t.Fatalf("find share cleanup jobs table: %v", err)
		}
		var activityColumn string
		if err := db.QueryRow(`
			SELECT name FROM pragma_table_info('shares')
			WHERE name = 'pending_activity_at'
		`).Scan(&activityColumn); err != nil {
			t.Fatalf("find pending activity column: %v", err)
		}
		var tokensTable string
		if err := db.QueryRow(`
			SELECT name FROM sqlite_master
			WHERE type = 'table' AND name = 'api_tokens'
		`).Scan(&tokensTable); err != nil {
			t.Fatalf("find api tokens table: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	}
}
