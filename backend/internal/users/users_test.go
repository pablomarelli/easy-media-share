package users_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestUpsertPreservesUserAndRefreshesProfile(t *testing.T) {
	t.Parallel()

	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	repository := users.NewRepository(db)

	first, err := repository.Upsert(context.Background(), users.Identity{
		ExternalID:  "authentik-id",
		Username:    "pablo",
		Email:       "old@example.com",
		DisplayName: "Pablo",
	})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	updated, err := repository.Upsert(context.Background(), users.Identity{
		ExternalID:  "authentik-id",
		Username:    "pablo",
		Email:       "new@example.com",
		DisplayName: "Pablo Marelli",
	})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	if first.ID != updated.ID {
		t.Fatalf("expected stable user ID, got %d and %d", first.ID, updated.ID)
	}
	if updated.Email != "new@example.com" || updated.DisplayName != "Pablo Marelli" {
		t.Fatalf("profile was not refreshed: %#v", updated)
	}
}
