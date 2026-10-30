package shares

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	StatusPending         = "pending"
	StatusActive          = "active"
	StatusRevoked         = "revoked"
	StatusExpired         = "expired"
	StatusCleanupPending  = "cleanup_pending"
	ExpirationGracePeriod = 24 * time.Hour
)

var (
	ErrNotFound = errors.New("share not found")
	ErrInvalid  = errors.New("invalid share")
	ErrConflict = errors.New("share conflict")
)

type Limits struct {
	MaxFileSize  int64
	MaxBatchSize int64
	MaxFiles     int
}

type FileInput struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
}

type ExpectedFile struct {
	ID          string `json:"id"`
	Position    int    `json:"position"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
}

type CompletedFile struct {
	ID          string
	AttemptID   string
	StorageKey  string
	Name        string
	ContentType string
	SizeBytes   int64
}

type OwnerShare struct {
	ID             string         `json:"id"`
	Status         string         `json:"status"`
	Title          string         `json:"title"`
	Message        string         `json:"message"`
	ExpiresAt      *int64         `json:"expiresAt"`
	ExpectedFiles  []ExpectedFile `json:"files"`
	CompletedFiles int            `json:"completedFiles"`
	PublicToken    string         `json:"publicToken,omitempty"`
	PublicPath     string         `json:"publicPath,omitempty"`
}

type OwnerShareSummary struct {
	ID              string `json:"id"`
	Status          string `json:"status"`
	Title           string `json:"title"`
	ExpiresAt       *int64 `json:"expiresAt"`
	CreatedAt       int64  `json:"createdAt"`
	ExpectedFiles   int    `json:"expectedFiles"`
	CompletedFiles  int    `json:"completedFiles"`
	PublicPath      string `json:"publicPath,omitempty"`
	ThumbnailFileID string `json:"thumbnailFileId,omitempty"`
}

type OwnerPublicLink struct {
	PublicToken string `json:"publicToken"`
	PublicPath  string `json:"publicPath"`
}

type OwnerAccess struct {
	Status      string `json:"status"`
	PublicToken string `json:"publicToken"`
	PublicPath  string `json:"publicPath"`
}

type OwnerCleanup struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type CleanupJob struct {
	ShareID     string
	StorageKeys []string
	AttemptIDs  []string
	Attempts    int
}

type ExpirationUpdate struct {
	Set   bool
	Value *int64
}

type ShareUpdate struct {
	Title     *string
	Message   *string
	ExpiresAt ExpirationUpdate
}

type PublicFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
}

type PublicDownload struct {
	ID          string
	StorageKey  string
	Name        string
	ContentType string
	SizeBytes   int64
}

type PublicShare struct {
	Title     string       `json:"title"`
	Message   string       `json:"message"`
	ExpiresAt *int64       `json:"expiresAt"`
	Files     []PublicFile `json:"files"`
}

type Service struct {
	db     *sql.DB
	limits Limits
	now    func() time.Time
}

type Option func(*Service)

func WithClock(now func() time.Time) Option {
	return func(service *Service) {
		service.now = now
	}
}

func New(db *sql.DB, limits Limits, options ...Option) *Service {
	service := &Service{db: db, limits: limits, now: time.Now}
	for _, option := range options {
		option(service)
	}
	return service
}

func (service *Service) Create(ctx context.Context, ownerID int64, files []FileInput) (OwnerShare, error) {
	if len(files) == 0 || len(files) > service.limits.MaxFiles {
		return OwnerShare{}, ErrInvalid
	}

	normalized := make([]FileInput, len(files))
	var total int64
	for index, file := range files {
		file.Name = safeFilename(file.Name)
		file.ContentType = contentType(file.ContentType)
		if file.Name == "" || len(file.Name) > 255 || file.SizeBytes < 0 || file.SizeBytes > service.limits.MaxFileSize {
			return OwnerShare{}, ErrInvalid
		}
		total += file.SizeBytes
		if total > service.limits.MaxBatchSize {
			return OwnerShare{}, ErrInvalid
		}
		normalized[index] = file
	}

	shareID, err := randomID(16)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("generate share ID: %w", err)
	}
	token, err := randomID(32)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("generate public token: %w", err)
	}
	now := service.now()
	expiresAt := now.Add(7 * 24 * time.Hour).Unix()

	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("begin share creation: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO shares (id, owner_id, public_token, title, expires_at, status, pending_activity_at)
		VALUES (?, ?, ?, 'Shared files', ?, ?, ?)
	`, shareID, ownerID, token, expiresAt, StatusPending, now.UnixNano()); err != nil {
		return OwnerShare{}, fmt.Errorf("create pending share: %w", err)
	}

	expected := make([]ExpectedFile, len(normalized))
	for index, file := range normalized {
		expectedID, err := randomID(16)
		if err != nil {
			return OwnerShare{}, fmt.Errorf("generate expected file ID: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO share_expected_files (id, share_id, position, original_name, content_type, size_bytes)
			VALUES (?, ?, ?, ?, ?, ?)
		`, expectedID, shareID, index, file.Name, file.ContentType, file.SizeBytes); err != nil {
			return OwnerShare{}, fmt.Errorf("create expected file: %w", err)
		}
		expected[index] = ExpectedFile{ID: expectedID, Position: index, Name: file.Name, ContentType: file.ContentType, SizeBytes: file.SizeBytes}
	}

	if err := tx.Commit(); err != nil {
		return OwnerShare{}, fmt.Errorf("commit share creation: %w", err)
	}
	return OwnerShare{
		ID: shareID, Status: StatusPending, Title: "Shared files", ExpiresAt: &expiresAt,
		ExpectedFiles: expected,
	}, nil
}

func (service *Service) ReserveUpload(ctx context.Context, ownerID int64, shareID, expectedFileID, attemptID, name, fileType string, size int64) error {
	now := service.now()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upload reservation: %w", err)
	}
	defer tx.Rollback()

	var expectedName, expectedType string
	var expectedSize int64
	var reservedAttemptID sql.NullString
	var completedFileID sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT expected.original_name, expected.content_type, expected.size_bytes,
		       expected.reserved_attempt_id, expected.completed_file_id
		FROM share_expected_files expected
		JOIN shares ON shares.id = expected.share_id
		WHERE expected.id = ? AND expected.share_id = ? AND shares.owner_id = ?
		  AND shares.status = ? AND shares.deleted_at IS NULL
	`, expectedFileID, shareID, ownerID, StatusPending).Scan(&expectedName, &expectedType, &expectedSize, &reservedAttemptID, &completedFileID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("validate expected upload: %w", err)
	}
	if completedFileID.Valid {
		return ErrConflict
	}
	if safeFilename(name) != expectedName || contentType(fileType) != expectedType || size != expectedSize {
		return ErrInvalid
	}
	if reservedAttemptID.Valid {
		return ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE share_expected_files SET reserved_attempt_id = ?, reserved_at = ?
		WHERE id = ? AND reserved_attempt_id IS NULL
	`, attemptID, now.Unix(), expectedFileID); err != nil {
		return fmt.Errorf("reserve expected upload: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares SET pending_activity_at = MAX(pending_activity_at, ?)
		WHERE id = ? AND owner_id = ? AND status = ? AND deleted_at IS NULL
	`, now.UnixNano(), shareID, ownerID, StatusPending); err != nil {
		return fmt.Errorf("touch pending share reservation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upload reservation: %w", err)
	}
	return nil
}

func (service *Service) ReleaseUpload(ctx context.Context, shareID, expectedFileID, attemptID string) error {
	_, err := service.db.ExecContext(ctx, `
		UPDATE share_expected_files AS expected
		SET reserved_attempt_id = NULL, reserved_at = NULL
		WHERE id = ? AND share_id = ? AND reserved_attempt_id = ? AND completed_file_id IS NULL
		  AND EXISTS (SELECT 1 FROM shares WHERE shares.id = expected.share_id AND shares.deleted_at IS NULL)
	`, expectedFileID, shareID, attemptID)
	if err != nil {
		return fmt.Errorf("release expected upload: %w", err)
	}
	return nil
}

func (service *Service) ReleaseOrphanedUploads(ctx context.Context, before time.Time, presentAttempts map[string]struct{}) error {
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin orphaned upload cleanup: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT expected.id, expected.reserved_attempt_id
		FROM share_expected_files expected
		JOIN shares ON shares.id = expected.share_id
		WHERE expected.completed_file_id IS NULL AND expected.reserved_attempt_id IS NOT NULL
		  AND shares.deleted_at IS NULL
		  AND expected.reserved_at < ?
	`, before.Unix())
	if err != nil {
		return fmt.Errorf("list orphaned uploads: %w", err)
	}
	var orphaned []string
	for rows.Next() {
		var expectedFileID, attemptID string
		if err := rows.Scan(&expectedFileID, &attemptID); err != nil {
			rows.Close()
			return fmt.Errorf("scan orphaned upload: %w", err)
		}
		if _, present := presentAttempts[attemptID]; !present {
			orphaned = append(orphaned, expectedFileID)
		}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close orphaned uploads: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list orphaned uploads: %w", err)
	}
	for _, expectedFileID := range orphaned {
		if _, err := tx.ExecContext(ctx, `
			UPDATE share_expected_files
			SET reserved_attempt_id = NULL, reserved_at = NULL
			WHERE id = ? AND completed_file_id IS NULL
		`, expectedFileID); err != nil {
			return fmt.Errorf("release orphaned upload: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit orphaned upload cleanup: %w", err)
	}
	return nil
}

func (service *Service) CompleteUpload(ctx context.Context, ownerID int64, shareID, expectedFileID string, file CompletedFile) error {
	activityAt := service.now().UnixNano()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upload completion: %w", err)
	}
	defer tx.Rollback()

	var expectedName, expectedType string
	var expectedSize int64
	var reservedAttemptID, completedFileID sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT expected.original_name, expected.content_type, expected.size_bytes,
		       expected.reserved_attempt_id, expected.completed_file_id
		FROM share_expected_files expected
		JOIN shares ON shares.id = expected.share_id
		WHERE expected.id = ? AND expected.share_id = ? AND shares.owner_id = ?
		  AND shares.deleted_at IS NULL
	`, expectedFileID, shareID, ownerID).Scan(&expectedName, &expectedType, &expectedSize, &reservedAttemptID, &completedFileID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load expected upload: %w", err)
	}
	if completedFileID.Valid {
		if completedFileID.String == file.ID {
			return tx.Commit()
		}
		return ErrConflict
	}
	if !reservedAttemptID.Valid || reservedAttemptID.String != file.AttemptID {
		return ErrConflict
	}

	file.Name = safeFilename(file.Name)
	file.ContentType = contentType(file.ContentType)
	if file.Name != expectedName || file.ContentType != expectedType || file.SizeBytes != expectedSize || file.ID == "" || file.StorageKey == "" {
		return ErrInvalid
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, file.ID, ownerID, shareID, file.StorageKey, file.Name, file.ContentType, file.SizeBytes); err != nil {
		return fmt.Errorf("save completed file: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE share_expected_files SET completed_file_id = ? WHERE id = ?
	`, file.ID, expectedFileID); err != nil {
		return fmt.Errorf("complete expected file: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares SET pending_activity_at = MAX(pending_activity_at, ?)
		WHERE id = ? AND owner_id = ? AND status = ? AND deleted_at IS NULL
	`, activityAt, shareID, ownerID, StatusPending); err != nil {
		return fmt.Errorf("touch pending share completion: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares
		SET status = ?, activated_at = unixepoch(), updated_at = unixepoch()
		WHERE id = ? AND status = ?
		  AND NOT EXISTS (
			SELECT 1 FROM share_expected_files
			WHERE share_id = ? AND completed_file_id IS NULL
		  )
	`, StatusActive, shareID, StatusPending, shareID); err != nil {
		return fmt.Errorf("activate completed share: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upload completion: %w", err)
	}
	return nil
}

func (service *Service) GetOwner(ctx context.Context, ownerID int64, shareID string) (OwnerShare, error) {
	var share OwnerShare
	var token string
	var expiresAt sql.NullInt64
	var expectedFiles int
	now := service.now().Unix()
	err := service.db.QueryRowContext(ctx, `
		SELECT shares.id,
		       CASE
		         WHEN shares.status IN (?, ?) AND shares.expires_at IS NOT NULL AND shares.expires_at <= ? THEN ?
		         ELSE shares.status
		       END,
		       shares.title, shares.message, shares.expires_at,
		       shares.public_token, COUNT(expected.id), COUNT(expected.completed_file_id)
		FROM shares
		LEFT JOIN share_expected_files expected ON expected.share_id = shares.id
		WHERE shares.id = ? AND shares.owner_id = ?
		  AND (shares.deleted_at IS NULL OR shares.status = ?)
		GROUP BY shares.id
	`, StatusActive, StatusRevoked, now, StatusExpired, shareID, ownerID, StatusCleanupPending).Scan(
		&share.ID, &share.Status, &share.Title, &share.Message, &expiresAt,
		&token, &expectedFiles, &share.CompletedFiles,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnerShare{}, ErrNotFound
	}
	if err != nil {
		return OwnerShare{}, fmt.Errorf("get owner share: %w", err)
	}
	if share.Status == StatusActive {
		share.PublicToken = token
		share.PublicPath = "/s/" + token
	}
	if expiresAt.Valid {
		share.ExpiresAt = &expiresAt.Int64
	}
	share.ExpectedFiles = make([]ExpectedFile, 0, expectedFiles)

	rows, err := service.db.QueryContext(ctx, `
		SELECT id, position, original_name, content_type, size_bytes
		FROM share_expected_files WHERE share_id = ? ORDER BY position
	`, shareID)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("list expected files: %w", err)
	}
	for rows.Next() {
		var file ExpectedFile
		if err := rows.Scan(&file.ID, &file.Position, &file.Name, &file.ContentType, &file.SizeBytes); err != nil {
			rows.Close()
			return OwnerShare{}, fmt.Errorf("scan expected file: %w", err)
		}
		share.ExpectedFiles = append(share.ExpectedFiles, file)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return OwnerShare{}, fmt.Errorf("list expected files: %w", err)
	}
	if err := rows.Close(); err != nil {
		return OwnerShare{}, fmt.Errorf("close expected files: %w", err)
	}
	if len(share.ExpectedFiles) == 0 {
		fileRows, err := service.db.QueryContext(ctx, `
			SELECT id, original_name, content_type, size_bytes
			FROM files WHERE share_id = ? ORDER BY created_at, id
		`, shareID)
		if err != nil {
			return OwnerShare{}, fmt.Errorf("list existing share files: %w", err)
		}
		defer fileRows.Close()
		for fileRows.Next() {
			file := ExpectedFile{Position: len(share.ExpectedFiles)}
			if err := fileRows.Scan(&file.ID, &file.Name, &file.ContentType, &file.SizeBytes); err != nil {
				return OwnerShare{}, fmt.Errorf("scan existing share file: %w", err)
			}
			share.ExpectedFiles = append(share.ExpectedFiles, file)
		}
		if err := fileRows.Err(); err != nil {
			return OwnerShare{}, fmt.Errorf("list existing share files: %w", err)
		}
		share.CompletedFiles = len(share.ExpectedFiles)
	}
	return share, nil
}

func (service *Service) ListOwner(ctx context.Context, ownerID int64, status string) ([]OwnerShareSummary, error) {
	if status != "" && status != StatusPending && status != StatusActive && status != StatusRevoked && status != StatusExpired && status != StatusCleanupPending {
		return nil, ErrInvalid
	}
	now := service.now().Unix()
	rows, err := service.db.QueryContext(ctx, `
		SELECT shares.id,
		       CASE
		         WHEN shares.status IN (?, ?) AND shares.expires_at IS NOT NULL AND shares.expires_at <= ? THEN ?
		         ELSE shares.status
		       END AS effective_status,
		       shares.title, shares.expires_at, shares.created_at, shares.public_token,
		       CASE WHEN COUNT(expected.id) = 0
		         THEN (SELECT COUNT(*) FROM files WHERE files.share_id = shares.id)
		         ELSE COUNT(expected.id)
		       END,
		       CASE WHEN COUNT(expected.id) = 0
		         THEN (SELECT COUNT(*) FROM files WHERE files.share_id = shares.id)
		         ELSE COUNT(expected.completed_file_id)
		       END,
		       CASE WHEN shares.status NOT IN ('pending', 'cleanup_pending') THEN (
		         SELECT COALESCE(image_expected.id, image_files.id)
		         FROM files image_files
		         LEFT JOIN share_expected_files image_expected ON image_expected.completed_file_id = image_files.id
		         WHERE image_files.share_id = shares.id AND image_files.owner_id = shares.owner_id
		           AND image_files.content_type IN ('image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp')
		         ORDER BY image_expected.position IS NULL, image_expected.position, image_files.created_at, image_files.id
		         LIMIT 1
		       ) END
		FROM shares
		LEFT JOIN share_expected_files expected ON expected.share_id = shares.id
		WHERE shares.owner_id = ?
		  AND (shares.deleted_at IS NULL OR shares.status = ?)
		  AND (? = '' OR CASE
		         WHEN shares.status IN (?, ?) AND shares.expires_at IS NOT NULL AND shares.expires_at <= ? THEN ?
		         ELSE shares.status
		       END = ?)
		GROUP BY shares.id
		ORDER BY shares.created_at DESC, shares.rowid DESC
	`, StatusActive, StatusRevoked, now, StatusExpired, ownerID, StatusCleanupPending, status, StatusActive, StatusRevoked, now, StatusExpired, status)
	if err != nil {
		return nil, fmt.Errorf("list owner shares: %w", err)
	}
	defer rows.Close()
	ownerShares := make([]OwnerShareSummary, 0)
	for rows.Next() {
		var share OwnerShareSummary
		var expiresAt sql.NullInt64
		var token string
		var thumbnailFileID sql.NullString
		if err := rows.Scan(
			&share.ID, &share.Status, &share.Title, &expiresAt, &share.CreatedAt, &token,
			&share.ExpectedFiles, &share.CompletedFiles,
			&thumbnailFileID,
		); err != nil {
			return nil, fmt.Errorf("scan owner share: %w", err)
		}
		if expiresAt.Valid {
			share.ExpiresAt = &expiresAt.Int64
		}
		share.ThumbnailFileID = thumbnailFileID.String
		if share.Status == StatusActive {
			share.PublicPath = "/s/" + token
		}
		ownerShares = append(ownerShares, share)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list owner shares: %w", err)
	}
	return ownerShares, nil
}

func (service *Service) UpdateOwner(ctx context.Context, ownerID int64, shareID string, update ShareUpdate) (OwnerShare, error) {
	now := service.now().Unix()
	if update.Title == nil && update.Message == nil && !update.ExpiresAt.Set {
		return OwnerShare{}, ErrInvalid
	}
	if update.ExpiresAt.Set && update.ExpiresAt.Value != nil && *update.ExpiresAt.Value <= now {
		return OwnerShare{}, ErrInvalid
	}

	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("begin share update: %w", err)
	}
	defer tx.Rollback()
	var status, title, message string
	var expiresAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		SELECT status, title, message, expires_at
		FROM shares
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, shareID, ownerID).Scan(&status, &title, &message, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnerShare{}, ErrNotFound
	}
	if err != nil {
		return OwnerShare{}, fmt.Errorf("load share for update: %w", err)
	}
	if status != StatusPending && status != StatusActive && status != StatusRevoked {
		return OwnerShare{}, ErrConflict
	}
	wasExpired := (status == StatusActive || status == StatusRevoked) && expiresAt.Valid && expiresAt.Int64 <= now
	if wasExpired && expiresAt.Int64 <= now-int64(ExpirationGracePeriod/time.Second) {
		return OwnerShare{}, ErrConflict
	}
	if update.Title != nil {
		title, err = normalizedTitle(*update.Title)
		if err != nil {
			return OwnerShare{}, err
		}
	}
	if update.Message != nil {
		if !validMessage(*update.Message) {
			return OwnerShare{}, ErrInvalid
		}
		message = *update.Message
	}
	if update.ExpiresAt.Set {
		if update.ExpiresAt.Value == nil {
			expiresAt = sql.NullInt64{}
		} else {
			expiresAt = sql.NullInt64{Int64: *update.ExpiresAt.Value, Valid: true}
		}
		if status == StatusRevoked && wasExpired {
			status = StatusActive
		}
	}
	var expiration any
	if expiresAt.Valid {
		expiration = expiresAt.Int64
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares
		SET status = ?, title = ?, message = ?, expires_at = ?, updated_at = ?
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, status, title, message, expiration, now, shareID, ownerID); err != nil {
		return OwnerShare{}, fmt.Errorf("update share: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return OwnerShare{}, fmt.Errorf("commit share update: %w", err)
	}
	return service.GetOwner(ctx, ownerID, shareID)
}

func (service *Service) RotateOwnerToken(ctx context.Context, ownerID int64, shareID string) (OwnerPublicLink, error) {
	now := service.now().Unix()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerPublicLink{}, fmt.Errorf("begin share token rotation: %w", err)
	}
	defer tx.Rollback()
	var status string
	var expiresAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		SELECT status, expires_at
		FROM shares
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, shareID, ownerID).Scan(&status, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnerPublicLink{}, ErrNotFound
	}
	if err != nil {
		return OwnerPublicLink{}, fmt.Errorf("load share for token rotation: %w", err)
	}
	if status != StatusActive || (expiresAt.Valid && expiresAt.Int64 <= now) {
		return OwnerPublicLink{}, ErrConflict
	}
	token, err := randomID(32)
	if err != nil {
		return OwnerPublicLink{}, fmt.Errorf("generate rotated public token: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares SET public_token = ?, updated_at = ?
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, token, now, shareID, ownerID); err != nil {
		return OwnerPublicLink{}, fmt.Errorf("rotate public token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return OwnerPublicLink{}, fmt.Errorf("commit public token rotation: %w", err)
	}
	return OwnerPublicLink{PublicToken: token, PublicPath: "/s/" + token}, nil
}

func (service *Service) SetOwnerAccess(ctx context.Context, ownerID int64, shareID, desiredStatus string) (OwnerAccess, error) {
	if desiredStatus != StatusActive && desiredStatus != StatusRevoked {
		return OwnerAccess{}, ErrInvalid
	}
	now := service.now().Unix()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerAccess{}, fmt.Errorf("begin share access update: %w", err)
	}
	defer tx.Rollback()
	var status, token string
	var expiresAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		SELECT status, public_token, expires_at
		FROM shares
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, shareID, ownerID).Scan(&status, &token, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnerAccess{}, ErrNotFound
	}
	if err != nil {
		return OwnerAccess{}, fmt.Errorf("load share access: %w", err)
	}
	if (status != StatusActive && status != StatusRevoked) || (expiresAt.Valid && expiresAt.Int64 <= now) {
		return OwnerAccess{}, ErrConflict
	}
	if status != desiredStatus {
		if _, err := tx.ExecContext(ctx, `
			UPDATE shares SET status = ?, updated_at = ?
			WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
		`, desiredStatus, now, shareID, ownerID); err != nil {
			return OwnerAccess{}, fmt.Errorf("update share access: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return OwnerAccess{}, fmt.Errorf("commit share access update: %w", err)
	}
	access := OwnerAccess{Status: desiredStatus}
	if desiredStatus == StatusActive {
		access.PublicToken = token
		access.PublicPath = "/s/" + token
	}
	return access, nil
}

func (service *Service) QueueOwnerCleanup(ctx context.Context, ownerID int64, shareID string) (OwnerCleanup, error) {
	now := service.now().Unix()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerCleanup{}, fmt.Errorf("begin owner cleanup: %w", err)
	}
	defer tx.Rollback()
	var status string
	var deletedAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		SELECT status, deleted_at FROM shares WHERE id = ? AND owner_id = ?
	`, shareID, ownerID).Scan(&status, &deletedAt)
	if errors.Is(err, sql.ErrNoRows) || deletedAt.Valid && status != StatusCleanupPending {
		return OwnerCleanup{}, ErrNotFound
	}
	if err != nil {
		return OwnerCleanup{}, fmt.Errorf("load share for cleanup: %w", err)
	}
	if status != StatusCleanupPending {
		if _, err := tx.ExecContext(ctx, `
			UPDATE shares SET status = ?, deleted_at = ?, updated_at = ?
			WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
		`, StatusCleanupPending, now, now, shareID, ownerID); err != nil {
			return OwnerCleanup{}, fmt.Errorf("mark share cleanup pending: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO share_cleanup_jobs (share_id, reason, requested_at, not_before)
		VALUES (?, 'owner_delete', ?, ?)
	`, shareID, now, now); err != nil {
		return OwnerCleanup{}, fmt.Errorf("queue share cleanup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return OwnerCleanup{}, fmt.Errorf("commit owner cleanup: %w", err)
	}
	return OwnerCleanup{ID: shareID, Status: StatusCleanupPending}, nil
}

func (service *Service) TouchUploadActivity(ctx context.Context, ownerID int64, shareID, expectedFileID, attemptID string) error {
	now := service.now().UnixNano()
	result, err := service.db.ExecContext(ctx, `
		UPDATE shares
		SET pending_activity_at = MAX(pending_activity_at, ?)
		WHERE id = ? AND owner_id = ? AND status = ? AND deleted_at IS NULL
		  AND EXISTS (
			SELECT 1 FROM share_expected_files expected
			WHERE expected.id = ? AND expected.share_id = shares.id
			  AND expected.reserved_attempt_id = ? AND expected.completed_file_id IS NULL
		  )
	`, now, shareID, ownerID, StatusPending, expectedFileID, attemptID)
	if err != nil {
		return fmt.Errorf("touch pending upload activity: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read pending upload activity update: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (service *Service) QueueAbandonedPending(ctx context.Context, maxIdle time.Duration) (int, error) {
	if maxIdle <= 0 {
		return 0, ErrInvalid
	}
	now := service.now()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin abandoned pending cleanup: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		WITH abandoned AS (
			SELECT id FROM shares
			WHERE status = ? AND deleted_at IS NULL AND pending_activity_at <= ?
			ORDER BY pending_activity_at, id
			LIMIT 100
		)
		UPDATE shares
		SET status = ?, deleted_at = ?, updated_at = ?
		WHERE id IN (SELECT id FROM abandoned)
		  AND status = ? AND deleted_at IS NULL AND pending_activity_at <= ?
		RETURNING id
	`, StatusPending, now.Add(-maxIdle).UnixNano(), StatusCleanupPending, now.Unix(), now.Unix(), StatusPending, now.Add(-maxIdle).UnixNano())
	if err != nil {
		return 0, fmt.Errorf("mark abandoned pending shares: %w", err)
	}
	var shareIDs []string
	for rows.Next() {
		var shareID string
		if err := rows.Scan(&shareID); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan abandoned pending share: %w", err)
		}
		shareIDs = append(shareIDs, shareID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("mark abandoned pending shares: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close abandoned pending shares: %w", err)
	}
	for _, shareID := range shareIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO share_cleanup_jobs (share_id, reason, requested_at, not_before)
			VALUES (?, 'abandoned_pending', ?, ?)
		`, shareID, now.Unix(), now.Unix()); err != nil {
			return 0, fmt.Errorf("queue abandoned pending share: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit abandoned pending cleanup: %w", err)
	}
	return len(shareIDs), nil
}

func (service *Service) QueueExpired(ctx context.Context, gracePeriod time.Duration) (int, error) {
	if gracePeriod <= 0 {
		return 0, ErrInvalid
	}
	now := service.now()
	cutoff := now.Add(-gracePeriod).Unix()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin expired share cleanup: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		WITH expired AS (
			SELECT id FROM shares
			WHERE status IN (?, ?) AND deleted_at IS NULL
			  AND expires_at IS NOT NULL AND expires_at <= ?
			ORDER BY expires_at, id
			LIMIT 100
		)
		UPDATE shares
		SET status = ?, deleted_at = ?, updated_at = ?
		WHERE id IN (SELECT id FROM expired)
		  AND status IN (?, ?) AND deleted_at IS NULL
		  AND expires_at IS NOT NULL AND expires_at <= ?
		RETURNING id
	`, StatusActive, StatusRevoked, cutoff, StatusCleanupPending, now.Unix(), now.Unix(), StatusActive, StatusRevoked, cutoff)
	if err != nil {
		return 0, fmt.Errorf("mark expired shares for cleanup: %w", err)
	}
	var shareIDs []string
	for rows.Next() {
		var shareID string
		if err := rows.Scan(&shareID); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan expired share: %w", err)
		}
		shareIDs = append(shareIDs, shareID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("mark expired shares for cleanup: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close expired shares: %w", err)
	}
	for _, shareID := range shareIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO share_cleanup_jobs (share_id, reason, requested_at, not_before)
			VALUES (?, 'expired', ?, ?)
		`, shareID, now.Unix(), now.Unix()); err != nil {
			return 0, fmt.Errorf("queue expired share: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit expired share cleanup: %w", err)
	}
	return len(shareIDs), nil
}

func (service *Service) DueCleanupJobs(ctx context.Context, before time.Time) ([]CleanupJob, error) {
	rows, err := service.db.QueryContext(ctx, `
		SELECT share_id, attempt_count
		FROM share_cleanup_jobs
		WHERE not_before <= ?
		ORDER BY requested_at, share_id
		LIMIT 100
	`, before.Unix())
	if err != nil {
		return nil, fmt.Errorf("list due share cleanups: %w", err)
	}
	var jobs []CleanupJob
	for rows.Next() {
		var job CleanupJob
		if err := rows.Scan(&job.ShareID, &job.Attempts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan due share cleanup: %w", err)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("list due share cleanups: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close due share cleanups: %w", err)
	}
	for index := range jobs {
		keys, err := service.cleanupValues(ctx, `SELECT storage_key FROM files WHERE share_id = ?`, jobs[index].ShareID)
		if err != nil {
			return nil, fmt.Errorf("list cleanup storage keys: %w", err)
		}
		attempts, err := service.cleanupValues(ctx, `
			SELECT reserved_attempt_id FROM share_expected_files
			WHERE share_id = ? AND reserved_attempt_id IS NOT NULL
		`, jobs[index].ShareID)
		if err != nil {
			return nil, fmt.Errorf("list cleanup upload attempts: %w", err)
		}
		jobs[index].StorageKeys = keys
		jobs[index].AttemptIDs = attempts
	}
	return jobs, nil
}

func (service *Service) DeferCleanup(ctx context.Context, shareID string, attempts int, cause error, now time.Time) error {
	shift := min(attempts, 9)
	delay := min(5*time.Second*time.Duration(1<<shift), time.Hour)
	message := cause.Error()
	if len(message) > 1000 {
		message = message[:1000]
	}
	_, err := service.db.ExecContext(ctx, `
		UPDATE share_cleanup_jobs
		SET attempt_count = attempt_count + 1, last_error = ?, not_before = ?
		WHERE share_id = ?
	`, message, now.Add(delay).Unix(), shareID)
	if err != nil {
		return fmt.Errorf("defer share cleanup: %w", err)
	}
	return nil
}

func (service *Service) cleanupValues(ctx context.Context, query, shareID string) ([]string, error) {
	rows, err := service.db.QueryContext(ctx, query, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (service *Service) FinalizeCleanup(ctx context.Context, shareID string) error {
	result, err := service.db.ExecContext(ctx, `
		DELETE FROM shares
		WHERE id = ? AND status = ?
		  AND EXISTS (SELECT 1 FROM share_cleanup_jobs WHERE share_id = shares.id)
	`, shareID, StatusCleanupPending)
	if err != nil {
		return fmt.Errorf("finalize share cleanup: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read finalized share cleanup: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (service *Service) UploadAvailable(ctx context.Context, ownerID int64, shareID, expectedFileID, attemptID string) bool {
	var available bool
	err := service.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM share_expected_files expected
			JOIN shares ON shares.id = expected.share_id
			WHERE expected.id = ? AND expected.share_id = ? AND expected.reserved_attempt_id = ?
			  AND expected.completed_file_id IS NULL
			  AND shares.owner_id = ? AND shares.status = ? AND shares.deleted_at IS NULL
		)
	`, expectedFileID, shareID, attemptID, ownerID, StatusPending).Scan(&available)
	return err == nil && available
}

func (service *Service) GetPublic(ctx context.Context, token string) (PublicShare, error) {
	var shareID string
	var share PublicShare
	var expiresAt sql.NullInt64
	now := service.now().Unix()
	err := service.db.QueryRowContext(ctx, `
		SELECT id, title, message, expires_at
		FROM shares
		WHERE public_token = ? AND status = ? AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > ?)
	`, token, StatusActive, now).Scan(&shareID, &share.Title, &share.Message, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicShare{}, ErrNotFound
	}
	if err != nil {
		return PublicShare{}, fmt.Errorf("get public share: %w", err)
	}
	if expiresAt.Valid {
		share.ExpiresAt = &expiresAt.Int64
	}

	rows, err := service.db.QueryContext(ctx, `
		SELECT files.id, files.original_name, files.content_type, files.size_bytes
		FROM files
		LEFT JOIN share_expected_files expected ON expected.completed_file_id = files.id
		WHERE files.share_id = ?
		ORDER BY expected.position IS NULL, expected.position, files.created_at, files.id
	`, shareID)
	if err != nil {
		return PublicShare{}, fmt.Errorf("list public files: %w", err)
	}
	defer rows.Close()
	share.Files = make([]PublicFile, 0)
	for rows.Next() {
		var file PublicFile
		if err := rows.Scan(&file.ID, &file.Name, &file.ContentType, &file.SizeBytes); err != nil {
			return PublicShare{}, fmt.Errorf("scan public file: %w", err)
		}
		share.Files = append(share.Files, file)
	}
	return share, rows.Err()
}

func (service *Service) GetPublicFile(ctx context.Context, token, fileID string) (PublicDownload, error) {
	var file PublicDownload
	now := service.now().Unix()
	err := service.db.QueryRowContext(ctx, `
		SELECT files.id, files.storage_key, files.original_name, files.content_type, files.size_bytes
		FROM files
		JOIN shares ON shares.id = files.share_id
		WHERE shares.public_token = ? AND files.id = ?
		  AND shares.status = ? AND shares.deleted_at IS NULL
		  AND (shares.expires_at IS NULL OR shares.expires_at > ?)
	`, token, fileID, StatusActive, now).Scan(&file.ID, &file.StorageKey, &file.Name, &file.ContentType, &file.SizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicDownload{}, ErrNotFound
	}
	if err != nil {
		return PublicDownload{}, fmt.Errorf("get public file: %w", err)
	}
	return file, nil
}

func (service *Service) GetPublicDownloads(ctx context.Context, token string) ([]PublicDownload, error) {
	var shareID string
	now := service.now().Unix()
	err := service.db.QueryRowContext(ctx, `
		SELECT id FROM shares
		WHERE public_token = ? AND status = ? AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > ?)
	`, token, StatusActive, now).Scan(&shareID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get public downloads share: %w", err)
	}

	rows, err := service.db.QueryContext(ctx, `
		SELECT files.id, files.storage_key, files.original_name, files.content_type, files.size_bytes
		FROM files
		LEFT JOIN share_expected_files expected ON expected.completed_file_id = files.id
		WHERE files.share_id = ?
		ORDER BY expected.position IS NULL, expected.position, files.created_at, files.id
	`, shareID)
	if err != nil {
		return nil, fmt.Errorf("list public downloads: %w", err)
	}
	defer rows.Close()
	files := make([]PublicDownload, 0)
	for rows.Next() {
		var file PublicDownload
		if err := rows.Scan(&file.ID, &file.StorageKey, &file.Name, &file.ContentType, &file.SizeBytes); err != nil {
			return nil, fmt.Errorf("scan public download: %w", err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list public downloads: %w", err)
	}
	return files, nil
}

func randomID(bytes int) (string, error) {
	value := make([]byte, bytes)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func safeFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	return name
}

func normalizedTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "Shared files", nil
	}
	if utf8.RuneCountInString(title) > 255 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return "", ErrInvalid
	}
	return title, nil
}

func validMessage(message string) bool {
	if utf8.RuneCountInString(message) > 4000 {
		return false
	}
	return strings.IndexFunc(message, func(character rune) bool {
		return unicode.IsControl(character) && character != '\n' && character != '\r' && character != '\t'
	}) < 0
}

func contentType(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "application/octet-stream"
	}
	return value
}
