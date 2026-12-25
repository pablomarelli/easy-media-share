package tokens_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/tokens"
)

func TestTokenLifecycleAndOwnership(t *testing.T) {
	t.Parallel()

	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()

	for id := int64(1); id <= 2; id++ {
		if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (?, ?, ?, ?, ?)`,
			id, id, "user", "user@example.com", "User"); err != nil {
			t.Fatalf("insert user %d: %v", id, err)
		}
	}

	service := tokens.New(db)

	if _, err := service.Create(context.Background(), 1, "   "); err != tokens.ErrInvalid {
		t.Fatalf("expected invalid empty name, got %v", err)
	}

	created, err := service.Create(context.Background(), 1, "MacBook Pro")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	if !strings.HasPrefix(created.Secret, tokens.TokenPrefix) || created.Prefix == "" || created.Name != "MacBook Pro" {
		t.Fatalf("unexpected created token: %#v", created)
	}

	user, err := service.AuthenticateToken(context.Background(), created.Secret)
	if err != nil {
		t.Fatalf("authenticate token: %v", err)
	}
	if user.ID != 1 {
		t.Fatalf("expected user 1, got %#v", user)
	}

	listed, err := service.List(context.Background(), 1)
	if err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID || listed[0].LastUsedAt == nil {
		t.Fatalf("expected 1 used token, got %#v", listed)
	}

	otherList, err := service.List(context.Background(), 2)
	if err != nil {
		t.Fatalf("list other user tokens: %v", err)
	}
	if len(otherList) != 0 {
		t.Fatalf("other user saw tokens: %#v", otherList)
	}

	if err := service.Delete(context.Background(), 2, created.ID); err != tokens.ErrNotFound {
		t.Fatalf("expected not found deleting another user's token, got %v", err)
	}

	if err := service.Delete(context.Background(), 1, created.ID); err != nil {
		t.Fatalf("delete token: %v", err)
	}

	if _, err := service.AuthenticateToken(context.Background(), created.Secret); err != tokens.ErrNotFound {
		t.Fatalf("expected revoked token to fail auth, got %v", err)
	}
}
