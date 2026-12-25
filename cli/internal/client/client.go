package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const tusVersion = "1.0.0"

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

type UploadConfig struct {
	MaxFileSize     int64 `json:"maxFileSize"`
	MaxDropSize     int64 `json:"maxDropSize"`
	MaxFilesPerDrop int   `json:"maxFilesPerDrop"`
	ChunkSize       int64 `json:"chunkSize"`
}

type ShareFileInput struct {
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

type OwnerShare struct {
	ID             string         `json:"id"`
	Status         string         `json:"status"`
	Title          string         `json:"title"`
	Message        string         `json:"message"`
	ExpiresAt      *int64         `json:"expiresAt"`
	Files          []ExpectedFile `json:"files"`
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

type ShareOptions struct {
	Title      string
	Message    string
	SetExpires bool
	ExpiresAt  *int64
	OnProgress func(fileIndex, fileCount int, fileName string, uploadedBytes, totalBytes int64)
}

type ShareResult struct {
	Share     OwnerShare
	PublicURL string
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTPClient: &http.Client{
			Timeout: 0, // per-request timeouts handled via context/chunking
		},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) Me(ctx context.Context) (User, error) {
	var user User
	if err := c.doJSON(ctx, http.MethodGet, "/api/me", nil, &user); err != nil {
		return User{}, err
	}
	return user, nil
}

func (c *Client) UploadConfig(ctx context.Context) (UploadConfig, error) {
	var cfg UploadConfig
	if err := c.doJSON(ctx, http.MethodGet, "/api/uploads/config", nil, &cfg); err != nil {
		return UploadConfig{}, err
	}
	return cfg, nil
}

func (c *Client) ListShares(ctx context.Context) ([]OwnerShareSummary, error) {
	var list []OwnerShareSummary
	if err := c.doJSON(ctx, http.MethodGet, "/api/shares", nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (c *Client) ShareFiles(ctx context.Context, paths []string, opts ShareOptions) (ShareResult, error) {
	resolved, err := collectFiles(paths)
	if err != nil {
		return ShareResult{}, err
	}
	if len(resolved) == 0 {
		return ShareResult{}, errors.New("no files selected")
	}

	cfg, err := c.UploadConfig(ctx)
	if err != nil {
		return ShareResult{}, fmt.Errorf("load upload config: %w", err)
	}
	chunkSize := cfg.ChunkSize
	if chunkSize <= 0 {
		chunkSize = 5 * 1024 * 1024
	}
	if cfg.MaxFilesPerDrop > 0 && len(resolved) > cfg.MaxFilesPerDrop {
		return ShareResult{}, fmt.Errorf("too many files (%d > limit %d)", len(resolved), cfg.MaxFilesPerDrop)
	}

	var totalBytes int64
	inputs := make([]ShareFileInput, len(resolved))
	for i, f := range resolved {
		if cfg.MaxFileSize > 0 && f.size > cfg.MaxFileSize {
			return ShareResult{}, fmt.Errorf("%s exceeds max file size (%d bytes)", f.name, cfg.MaxFileSize)
		}
		totalBytes += f.size
		inputs[i] = ShareFileInput{
			Name:        f.name,
			ContentType: f.contentType,
			SizeBytes:   f.size,
		}
	}
	if cfg.MaxDropSize > 0 && totalBytes > cfg.MaxDropSize {
		return ShareResult{}, fmt.Errorf("batch exceeds max size (%d > %d bytes)", totalBytes, cfg.MaxDropSize)
	}

	var pending OwnerShare
	if err := c.doJSON(ctx, http.MethodPost, "/api/shares", map[string]any{"files": inputs}, &pending); err != nil {
		return ShareResult{}, fmt.Errorf("create share manifest: %w", err)
	}
	if len(pending.Files) != len(resolved) {
		return ShareResult{}, errors.New("server share manifest did not match file count")
	}

	for i, f := range resolved {
		expected := pending.Files[i]
		if err := c.uploadFileTus(ctx, pending.ID, expected, f, chunkSize, func(sent int64) {
			if opts.OnProgress != nil {
				opts.OnProgress(i+1, len(resolved), f.name, sent, f.size)
			}
		}); err != nil {
			return ShareResult{}, fmt.Errorf("upload %s: %w", f.name, err)
		}
	}

	updateBody := map[string]any{}
	if strings.TrimSpace(opts.Title) != "" {
		updateBody["title"] = strings.TrimSpace(opts.Title)
	}
	if strings.TrimSpace(opts.Message) != "" {
		updateBody["message"] = strings.TrimSpace(opts.Message)
	}
	if opts.SetExpires {
		updateBody["expiresAt"] = opts.ExpiresAt
	}

	var published OwnerShare
	if len(updateBody) > 0 {
		if err := c.doJSON(ctx, http.MethodPatch, "/api/shares/"+url.PathEscape(pending.ID), updateBody, &published); err != nil {
			return ShareResult{}, fmt.Errorf("update share metadata: %w", err)
		}
	} else {
		if err := c.doJSON(ctx, http.MethodGet, "/api/shares/"+url.PathEscape(pending.ID), nil, &published); err != nil {
			return ShareResult{}, fmt.Errorf("fetch published share: %w", err)
		}
	}
	if published.PublicPath == "" {
		return ShareResult{}, fmt.Errorf("share %s did not publish (status: %s)", published.ID, published.Status)
	}

	return ShareResult{
		Share:     published,
		PublicURL: c.BaseURL + published.PublicPath,
	}, nil
}

type localFile struct {
	path        string
	name        string
	contentType string
	size        int64
}

func collectFiles(paths []string) ([]localFile, error) {
	var out []localFile
	for _, raw := range paths {
		info, err := os.Stat(raw)
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", raw, err)
		}
		if info.IsDir() {
			err = filepath.WalkDir(raw, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					return nil
				}
				fi, err := d.Info()
				if err != nil {
					return err
				}
				if !fi.Mode().IsRegular() {
					return nil
				}
				out = append(out, localFile{
					path:        p,
					name:        filepath.Base(p),
					contentType: detectContentType(p),
					size:        fi.Size(),
				})
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("walk directory %s: %w", raw, err)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", raw)
		}
		out = append(out, localFile{
			path:        raw,
			name:        filepath.Base(raw),
			contentType: detectContentType(raw),
			size:        info.Size(),
		})
	}
	return out, nil
}

func detectContentType(path string) string {
	if ext := strings.ToLower(filepath.Ext(path)); ext != "" {
		if t := mime.TypeByExtension(ext); t != "" {
			if idx := strings.IndexByte(t, ';'); idx >= 0 {
				t = strings.TrimSpace(t[:idx])
			}
			if t != "" {
				return t
			}
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	if n == 0 {
		return "application/octet-stream"
	}
	detected := http.DetectContentType(buf[:n])
	if idx := strings.IndexByte(detected, ';'); idx >= 0 {
		detected = strings.TrimSpace(detected[:idx])
	}
	return detected
}

func (c *Client) uploadFileTus(
	ctx context.Context,
	shareID string,
	expected ExpectedFile,
	file localFile,
	chunkSize int64,
	onProgress func(sent int64),
) error {
	attemptID, err := randomHex(16)
	if err != nil {
		return err
	}

	uploadURL, err := c.createTusUpload(ctx, shareID, expected, file, attemptID)
	if err != nil {
		return err
	}

	f, err := os.Open(file.path)
	if err != nil {
		return err
	}
	defer f.Close()

	var offset int64
	if file.size == 0 {
		onProgress(0)
		return nil
	}

	buf := make([]byte, chunkSize)
	for offset < file.size {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		remaining := file.size - offset
		toRead := chunkSize
		if remaining < toRead {
			toRead = remaining
		}
		n, err := io.ReadFull(f, buf[:toRead])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}

		nextOffset, err := c.patchChunkWithRetry(ctx, uploadURL, offset, buf[:n])
		if err != nil {
			return err
		}
		offset = nextOffset
		onProgress(offset)
	}
	return nil
}

func (c *Client) createTusUpload(
	ctx context.Context,
	shareID string,
	expected ExpectedFile,
	file localFile,
	attemptID string,
) (string, error) {
	metadata := encodeTusMetadata(map[string]string{
		"filename":        file.name,
		"filetype":        file.contentType,
		"shareId":         shareID,
		"expectedFileId":  expected.ID,
		"uploadAttemptId": attemptID,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/uploads/", nil)
	if err != nil {
		return "", err
	}
	c.setAuthHeaders(req)
	req.Header.Set("Tus-Resumable", tusVersion)
	req.Header.Set("Upload-Length", strconv.FormatInt(file.size, 10))
	req.Header.Set("Upload-Metadata", metadata)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("tus create failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return "", errors.New("tus create missing Location header")
	}
	base, err := url.Parse(c.BaseURL + "/api/uploads/")
	if err != nil {
		return "", err
	}
	resolved, err := base.Parse(loc)
	if err != nil {
		return "", err
	}
	return resolved.String(), nil
}

func (c *Client) patchChunkWithRetry(ctx context.Context, uploadURL string, offset int64, chunk []byte) (int64, error) {
	backoff := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}
	var lastErr error
	for attempt, wait := range backoff {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(wait):
			}
			if serverOffset, headErr := c.headTusOffset(ctx, uploadURL); headErr == nil && serverOffset > offset {
				return serverOffset, nil
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, uploadURL, bytes.NewReader(chunk))
		if err != nil {
			return 0, err
		}
		c.setAuthHeaders(req)
		req.Header.Set("Tus-Resumable", tusVersion)
		req.Header.Set("Content-Type", "application/offset+octet-stream")
		req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))

		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
			nextStr := resp.Header.Get("Upload-Offset")
			nextOffset, parseErr := strconv.ParseInt(nextStr, 10, 64)
			if parseErr != nil {
				return offset + int64(len(chunk)), nil
			}
			return nextOffset, nil
		}
		lastErr = fmt.Errorf("tus patch failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusConflict && resp.StatusCode != http.StatusTooManyRequests {
			return 0, lastErr
		}
		if attempt == len(backoff)-1 {
			break
		}
	}
	return 0, lastErr
}

func (c *Client) headTusOffset(ctx context.Context, uploadURL string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, uploadURL, nil)
	if err != nil {
		return 0, err
	}
	c.setAuthHeaders(req)
	req.Header.Set("Tus-Resumable", tusVersion)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return 0, fmt.Errorf("tus head status %d", resp.StatusCode)
	}
	return strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var body io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	c.setAuthHeaders(req)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s %s failed (%d): %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode %s %s response: %w", method, path, err)
		}
	}
	return nil
}

func (c *Client) setAuthHeaders(req *http.Request) {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
}

func encodeTusMetadata(values map[string]string) string {
	parts := make([]string, 0, len(values))
	for key, value := range values {
		if value == "" {
			continue
		}
		parts = append(parts, key+" "+base64.StdEncoding.EncodeToString([]byte(value)))
	}
	return strings.Join(parts, ",")
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
