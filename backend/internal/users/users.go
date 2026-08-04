package users

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type User struct {
	ID          int64     `json:"id"`
	ExternalID  string    `json:"-"`
	Username    string    `json:"username"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName"`
	CreatedAt   time.Time `json:"createdAt"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
}

type Identity struct {
	ExternalID  string
	Username    string
	Email       string
	DisplayName string
}

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (repository *Repository) Upsert(ctx context.Context, identity Identity) (User, error) {
	const query = `
        INSERT INTO users (external_id, username, email, display_name)
        VALUES (?, ?, ?, ?)
        ON CONFLICT(external_id) DO UPDATE SET
            username = excluded.username,
            email = excluded.email,
            display_name = excluded.display_name,
            updated_at = unixepoch(),
            last_seen_at = unixepoch()
        RETURNING id, external_id, username, email, display_name, created_at, last_seen_at
    `

	var user User
	var createdAt int64
	var lastSeenAt int64
	err := repository.db.QueryRowContext(
		ctx,
		query,
		identity.ExternalID,
		identity.Username,
		identity.Email,
		identity.DisplayName,
	).Scan(
		&user.ID,
		&user.ExternalID,
		&user.Username,
		&user.Email,
		&user.DisplayName,
		&createdAt,
		&lastSeenAt,
	)
	if err != nil {
		return User{}, fmt.Errorf("upsert user: %w", err)
	}

	user.CreatedAt = time.Unix(createdAt, 0).UTC()
	user.LastSeenAt = time.Unix(lastSeenAt, 0).UTC()
	return user, nil
}
