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
)

const (
	StatusPending = "pending"
	StatusActive  = "active"
	StatusExpired = "expired"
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
	ExpectedFiles  []ExpectedFile `json:"files,omitempty"`
	CompletedFiles int            `json:"completedFiles"`
	PublicToken    string         `json:"publicToken,omitempty"`
	PublicPath     string         `json:"publicPath,omitempty"`
}

type OwnerShareSummary struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Title          string `json:"title"`
	ExpiresAt      *int64 `json:"expiresAt"`
	CreatedAt      int64  `json:"createdAt"`
	ExpectedFiles  int    `json:"expectedFiles"`
	CompletedFiles int    `json:"completedFiles"`
	PublicPath     string `json:"publicPath,omitempty"`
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

func New(db *sql.DB, limits Limits) *Service {
	return &Service{db: db, limits: limits, now: time.Now}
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
	expiresAt := service.now().Add(7 * 24 * time.Hour).Unix()

	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("begin share creation: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO shares (id, owner_id, public_token, title, expires_at, status)
		VALUES (?, ?, ?, 'Shared files', ?, ?)
	`, shareID, ownerID, token, expiresAt, StatusPending); err != nil {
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
		UPDATE share_expected_files SET reserved_attempt_id = ?, reserved_at = unixepoch()
		WHERE id = ? AND reserved_attempt_id IS NULL
	`, attemptID, expectedFileID); err != nil {
		return fmt.Errorf("reserve expected upload: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upload reservation: %w", err)
	}
	return nil
}

func (service *Service) ReleaseUpload(ctx context.Context, shareID, expectedFileID, attemptID string) error {
	_, err := service.db.ExecContext(ctx, `
		UPDATE share_expected_files SET reserved_attempt_id = NULL, reserved_at = NULL
		WHERE id = ? AND share_id = ? AND reserved_attempt_id = ? AND completed_file_id IS NULL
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
		SELECT id, reserved_attempt_id
		FROM share_expected_files
		WHERE completed_file_id IS NULL AND reserved_attempt_id IS NOT NULL
		  AND reserved_at < ?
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
	err := service.db.QueryRowContext(ctx, `
		SELECT shares.id,
		       CASE
		         WHEN shares.status = ? AND shares.expires_at IS NOT NULL AND shares.expires_at <= unixepoch() THEN ?
		         ELSE shares.status
		       END,
		       shares.title, shares.message, shares.expires_at,
		       shares.public_token, COUNT(expected.id), COUNT(expected.completed_file_id)
		FROM shares
		LEFT JOIN share_expected_files expected ON expected.share_id = shares.id
		WHERE shares.id = ? AND shares.owner_id = ? AND shares.deleted_at IS NULL
		GROUP BY shares.id
	`, StatusActive, StatusExpired, shareID, ownerID).Scan(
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

	rows, err := service.db.QueryContext(ctx, `
		SELECT id, position, original_name, content_type, size_bytes
		FROM share_expected_files WHERE share_id = ? ORDER BY position
	`, shareID)
	if err != nil {
		return OwnerShare{}, fmt.Errorf("list expected files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var file ExpectedFile
		if err := rows.Scan(&file.ID, &file.Position, &file.Name, &file.ContentType, &file.SizeBytes); err != nil {
			return OwnerShare{}, fmt.Errorf("scan expected file: %w", err)
		}
		share.ExpectedFiles = append(share.ExpectedFiles, file)
	}
	return share, rows.Err()
}

func (service *Service) ListOwner(ctx context.Context, ownerID int64, status string) ([]OwnerShareSummary, error) {
	if status != "" && status != StatusPending && status != StatusActive && status != StatusExpired {
		return nil, ErrInvalid
	}
	rows, err := service.db.QueryContext(ctx, `
		SELECT shares.id,
		       CASE
		         WHEN shares.status = ? AND shares.expires_at IS NOT NULL AND shares.expires_at <= unixepoch() THEN ?
		         ELSE shares.status
		       END AS effective_status,
		       shares.title, shares.expires_at, shares.created_at, shares.public_token,
		       COUNT(expected.id), COUNT(expected.completed_file_id)
		FROM shares
		LEFT JOIN share_expected_files expected ON expected.share_id = shares.id
		WHERE shares.owner_id = ? AND shares.deleted_at IS NULL
		  AND (? = '' OR CASE
		         WHEN shares.status = ? AND shares.expires_at IS NOT NULL AND shares.expires_at <= unixepoch() THEN ?
		         ELSE shares.status
		       END = ?)
		GROUP BY shares.id
		ORDER BY shares.created_at DESC, shares.rowid DESC
	`, StatusActive, StatusExpired, ownerID, status, StatusActive, StatusExpired, status)
	if err != nil {
		return nil, fmt.Errorf("list owner shares: %w", err)
	}
	defer rows.Close()
	ownerShares := make([]OwnerShareSummary, 0)
	for rows.Next() {
		var share OwnerShareSummary
		var expiresAt sql.NullInt64
		var token string
		if err := rows.Scan(
			&share.ID, &share.Status, &share.Title, &expiresAt, &share.CreatedAt, &token,
			&share.ExpectedFiles, &share.CompletedFiles,
		); err != nil {
			return nil, fmt.Errorf("scan owner share: %w", err)
		}
		if expiresAt.Valid {
			share.ExpiresAt = &expiresAt.Int64
		}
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

func (service *Service) GetPublic(ctx context.Context, token string) (PublicShare, error) {
	var shareID string
	var share PublicShare
	var expiresAt sql.NullInt64
	err := service.db.QueryRowContext(ctx, `
		SELECT id, title, message, expires_at
		FROM shares
		WHERE public_token = ? AND status = ? AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > unixepoch())
	`, token, StatusActive).Scan(&shareID, &share.Title, &share.Message, &expiresAt)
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
	err := service.db.QueryRowContext(ctx, `
		SELECT files.id, files.storage_key, files.original_name, files.content_type, files.size_bytes
		FROM files
		JOIN shares ON shares.id = files.share_id
		WHERE shares.public_token = ? AND files.id = ?
		  AND shares.status = ? AND shares.deleted_at IS NULL
		  AND (shares.expires_at IS NULL OR shares.expires_at > unixepoch())
	`, token, fileID, StatusActive).Scan(&file.ID, &file.StorageKey, &file.Name, &file.ContentType, &file.SizeBytes)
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
	err := service.db.QueryRowContext(ctx, `
		SELECT id FROM shares
		WHERE public_token = ? AND status = ? AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > unixepoch())
	`, token, StatusActive).Scan(&shareID)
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

func contentType(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "application/octet-stream"
	}
	return value
}
