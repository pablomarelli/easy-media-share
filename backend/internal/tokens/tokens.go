package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

const TokenPrefix = "ems_"

var (
	ErrInvalid  = errors.New("invalid api token")
	ErrNotFound = errors.New("api token not found")
)

type Token struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

type CreatedToken struct {
	Token
	Secret string `json:"token"`
}

type Service struct {
	db  *sql.DB
	now func() time.Time
}

func New(db *sql.DB) *Service {
	return &Service{db: db, now: time.Now}
}

func (service *Service) Create(ctx context.Context, userID int64, name string) (CreatedToken, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len(trimmed) > 80 {
		return CreatedToken{}, ErrInvalid
	}

	id, err := randomID(16)
	if err != nil {
		return CreatedToken{}, fmt.Errorf("generate token id: %w", err)
	}
	secretSuffix, err := randomID(32)
	if err != nil {
		return CreatedToken{}, fmt.Errorf("generate token secret: %w", err)
	}

	raw := TokenPrefix + secretSuffix
	prefix := raw
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	hash := hashToken(raw)
	createdAt := service.now().UTC().Truncate(time.Second)

	if _, err := service.db.ExecContext(ctx, `
		INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, id, userID, trimmed, prefix, hash, createdAt.Unix()); err != nil {
		return CreatedToken{}, fmt.Errorf("insert api token: %w", err)
	}

	return CreatedToken{
		Token: Token{
			ID:        id,
			Name:      trimmed,
			Prefix:    prefix,
			CreatedAt: createdAt,
		},
		Secret: raw,
	}, nil
}

func (service *Service) List(ctx context.Context, userID int64) ([]Token, error) {
	rows, err := service.db.QueryContext(ctx, `
		SELECT id, name, token_prefix, created_at, last_used_at
		FROM api_tokens
		WHERE user_id = ?
		ORDER BY created_at DESC, rowid DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	defer rows.Close()

	result := make([]Token, 0)
	for rows.Next() {
		var item Token
		var createdAt int64
		var lastUsedAt sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &item.Prefix, &createdAt, &lastUsedAt); err != nil {
			return nil, fmt.Errorf("scan api token: %w", err)
		}
		item.CreatedAt = time.Unix(createdAt, 0).UTC()
		if lastUsedAt.Valid {
			ts := time.Unix(lastUsedAt.Int64, 0).UTC()
			item.LastUsedAt = &ts
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api tokens: %w", err)
	}
	return result, nil
}

func (service *Service) Delete(ctx context.Context, userID int64, id string) error {
	result, err := service.db.ExecContext(ctx, `
		DELETE FROM api_tokens
		WHERE id = ? AND user_id = ?
	`, id, userID)
	if err != nil {
		return fmt.Errorf("delete api token: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted api token: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (service *Service) AuthenticateToken(ctx context.Context, rawToken string) (users.User, error) {
	if !strings.HasPrefix(rawToken, TokenPrefix) || len(rawToken) <= len(TokenPrefix) {
		return users.User{}, ErrNotFound
	}
	hash := hashToken(rawToken)

	var tokenID string
	var user users.User
	var createdAt int64
	var lastSeenAt int64
	err := service.db.QueryRowContext(ctx, `
		SELECT api_tokens.id, users.id, users.external_id, users.username, users.email,
		       users.display_name, users.created_at, users.last_seen_at
		FROM api_tokens
		JOIN users ON users.id = api_tokens.user_id
		WHERE api_tokens.token_hash = ?
	`, hash).Scan(
		&tokenID,
		&user.ID,
		&user.ExternalID,
		&user.Username,
		&user.Email,
		&user.DisplayName,
		&createdAt,
		&lastSeenAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return users.User{}, ErrNotFound
	}
	if err != nil {
		return users.User{}, fmt.Errorf("authenticate api token: %w", err)
	}

	now := service.now().UTC().Truncate(time.Second)
	_, _ = service.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now.Unix(), tokenID)
	_, _ = service.db.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE id = ?`, now.Unix(), user.ID)

	user.CreatedAt = time.Unix(createdAt, 0).UTC()
	user.LastSeenAt = now
	return user, nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomID(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
