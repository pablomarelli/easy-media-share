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
		if migrations != 2 {
			t.Fatalf("expected 2 migrations, got %d", migrations)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	}
}
