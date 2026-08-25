package httpserver_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

func TestShareHTTPVisibilityAndOwnership(t *testing.T) {
	db, shareService, ownerServer := shareTestServer(t, 1)
	createResponse := requestBody(t, ownerServer, http.MethodPost, "/api/shares", `{
		"files": [
			{"name":"first.txt","contentType":"text/plain","sizeBytes":5},
			{"name":"second.txt","contentType":"text/plain","sizeBytes":6}
		]
	}`)
	defer createResponse.Body.Close()
	if createResponse.StatusCode != http.StatusCreated {
		t.Fatalf("expected create status %d, got %d", http.StatusCreated, createResponse.StatusCode)
	}
	var pending shares.OwnerShare
	if err := json.NewDecoder(createResponse.Body).Decode(&pending); err != nil {
		t.Fatalf("decode pending share: %v", err)
	}
	if pending.Status != shares.StatusPending || pending.PublicToken != "" || pending.PublicPath != "" {
		t.Fatalf("pending response exposed a public link: %#v", pending)
	}
	pendingRotation := requestBody(t, ownerServer, http.MethodPost, "/api/shares/"+pending.ID+"/rotate-token", "")
	defer pendingRotation.Body.Close()
	if pendingRotation.StatusCode != http.StatusConflict {
		t.Fatalf("expected pending rotation status %d, got %d", http.StatusConflict, pendingRotation.StatusCode)
	}
	pendingList := request(t, ownerServer, http.MethodGet, "/api/shares?status=pending", "application/json")
	defer pendingList.Body.Close()
	if pendingList.StatusCode != http.StatusOK {
		t.Fatalf("expected owner list status %d, got %d", http.StatusOK, pendingList.StatusCode)
	}
	var listed []shares.OwnerShareSummary
	if err := json.NewDecoder(pendingList.Body).Decode(&listed); err != nil {
		t.Fatalf("decode owner shares: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != pending.ID {
		t.Fatalf("unexpected owner share list: %#v", listed)
	}
	invalidList := request(t, ownerServer, http.MethodGet, "/api/shares?status=unknown", "application/json")
	defer invalidList.Body.Close()
	if invalidList.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid filter status %d, got %d", http.StatusBadRequest, invalidList.StatusCode)
	}

	var pendingToken string
	if err := db.QueryRow("SELECT public_token FROM shares WHERE id = ?", pending.ID).Scan(&pendingToken); err != nil {
		t.Fatalf("load pending token for public request: %v", err)
	}
	pendingPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer pendingPublic.Body.Close()
	unknownPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/unknown", "application/json")
	defer unknownPublic.Body.Close()
	if pendingPublic.StatusCode != http.StatusNotFound || unknownPublic.StatusCode != http.StatusNotFound {
		t.Fatalf("pending and unknown tokens must both be hidden, got %d and %d", pendingPublic.StatusCode, unknownPublic.StatusCode)
	}

	_, _, otherOwnerServer := shareTestServerWithDatabase(t, db, shareService, 2)
	otherOwner := request(t, otherOwnerServer, http.MethodGet, "/api/shares/"+pending.ID, "application/json")
	defer otherOwner.Body.Close()
	if otherOwner.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed status %d for another owner, got %d", http.StatusNotFound, otherOwner.StatusCode)
	}
	otherOwnerList := request(t, otherOwnerServer, http.MethodGet, "/api/shares", "application/json")
	defer otherOwnerList.Body.Close()
	var otherShares []shares.OwnerShareSummary
	if err := json.NewDecoder(otherOwnerList.Body).Decode(&otherShares); err != nil {
		t.Fatalf("decode other owner shares: %v", err)
	}
	if len(otherShares) != 0 {
		t.Fatalf("other owner saw shares: %#v", otherShares)
	}

	for index, expected := range pending.ExpectedFiles {
		contents := []string{"first", "second"}[index]
		uploadID := "upload-" + expected.ID
		if err := shareService.ReserveUpload(context.Background(), 1, pending.ID, expected.ID, uploadID, expected.Name, expected.ContentType, int64(len(contents))); err != nil {
			t.Fatalf("reserve expected file: %v", err)
		}
		if err := shareService.CompleteUpload(context.Background(), 1, pending.ID, expected.ID, shares.CompletedFile{
			ID: uploadID, AttemptID: uploadID, StorageKey: uploadID,
			Name: expected.Name, ContentType: expected.ContentType, SizeBytes: int64(len(contents)),
		}); err != nil {
			t.Fatalf("complete expected file: %v", err)
		}
	}
	activePublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer activePublic.Body.Close()
	if activePublic.StatusCode != http.StatusOK {
		t.Fatalf("expected active public status %d, got %d", http.StatusOK, activePublic.StatusCode)
	}
	updateResponse := requestBody(t, ownerServer, http.MethodPatch, "/api/shares/"+pending.ID, `{
		"title":"Weekend files",
		"message":"Download anything you need.",
		"expiresAt":null
	}`)
	defer updateResponse.Body.Close()
	if updateResponse.StatusCode != http.StatusOK {
		t.Fatalf("expected update status %d, got %d", http.StatusOK, updateResponse.StatusCode)
	}
	var updated shares.OwnerShare
	if err := json.NewDecoder(updateResponse.Body).Decode(&updated); err != nil {
		t.Fatalf("decode updated share: %v", err)
	}
	if updated.Title != "Weekend files" || updated.Message != "Download anything you need." || updated.ExpiresAt != nil {
		t.Fatalf("unexpected updated share: %#v", updated)
	}
	updatedPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer updatedPublic.Body.Close()
	var publicShare shares.PublicShare
	if err := json.NewDecoder(updatedPublic.Body).Decode(&publicShare); err != nil {
		t.Fatalf("decode updated public share: %v", err)
	}
	if publicShare.Title != updated.Title || publicShare.Message != updated.Message || publicShare.ExpiresAt != nil {
		t.Fatalf("public metadata did not update immediately: %#v", publicShare)
	}
	rotation := requestBody(t, ownerServer, http.MethodPost, "/api/shares/"+pending.ID+"/rotate-token", "")
	defer rotation.Body.Close()
	if rotation.StatusCode != http.StatusOK {
		t.Fatalf("expected rotation status %d, got %d", http.StatusOK, rotation.StatusCode)
	}
	var rotated shares.OwnerPublicLink
	if err := json.NewDecoder(rotation.Body).Decode(&rotated); err != nil {
		t.Fatalf("decode rotated share: %v", err)
	}
	if rotated.PublicToken == "" || rotated.PublicToken == pendingToken || rotated.PublicPath == updated.PublicPath {
		t.Fatalf("unexpected rotated link: %#v", rotated)
	}
	oldPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+pendingToken, "application/json")
	defer oldPublic.Body.Close()
	if oldPublic.StatusCode != http.StatusNotFound {
		t.Fatalf("expected old token status %d, got %d", http.StatusNotFound, oldPublic.StatusCode)
	}
	newPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+rotated.PublicToken, "application/json")
	defer newPublic.Body.Close()
	if newPublic.StatusCode != http.StatusOK {
		t.Fatalf("expected rotated token status %d, got %d", http.StatusOK, newPublic.StatusCode)
	}
	revoke := requestBody(t, ownerServer, http.MethodPut, "/api/shares/"+pending.ID+"/access", `{"status":"revoked"}`)
	defer revoke.Body.Close()
	if revoke.StatusCode != http.StatusOK {
		t.Fatalf("expected revoke status %d, got %d", http.StatusOK, revoke.StatusCode)
	}
	var revoked shares.OwnerAccess
	if err := json.NewDecoder(revoke.Body).Decode(&revoked); err != nil {
		t.Fatalf("decode revoked access: %v", err)
	}
	if revoked.Status != shares.StatusRevoked || revoked.PublicToken != "" || revoked.PublicPath != "" {
		t.Fatalf("unexpected revoked access: %#v", revoked)
	}
	revokedPublic := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+rotated.PublicToken, "application/json")
	defer revokedPublic.Body.Close()
	if revokedPublic.StatusCode != http.StatusNotFound {
		t.Fatalf("expected revoked public status %d, got %d", http.StatusNotFound, revokedPublic.StatusCode)
	}
	reactivate := requestBody(t, ownerServer, http.MethodPut, "/api/shares/"+pending.ID+"/access", `{"status":"active"}`)
	defer reactivate.Body.Close()
	var reactivated shares.OwnerAccess
	if err := json.NewDecoder(reactivate.Body).Decode(&reactivated); err != nil {
		t.Fatalf("decode reactivated access: %v", err)
	}
	if reactivate.StatusCode != http.StatusOK || reactivated.Status != shares.StatusActive || reactivated.PublicToken != rotated.PublicToken {
		t.Fatalf("unexpected reactivated access: status %d, %#v", reactivate.StatusCode, reactivated)
	}
	invalidAccess := requestBody(t, ownerServer, http.MethodPut, "/api/shares/"+pending.ID+"/access", `{"status":"pending"}`)
	defer invalidAccess.Body.Close()
	if invalidAccess.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid access status %d, got %d", http.StatusBadRequest, invalidAccess.StatusCode)
	}
	malformedAccess := requestBody(t, ownerServer, http.MethodPut, "/api/shares/access", `{"status":"revoked"}`)
	defer malformedAccess.Body.Close()
	if malformedAccess.StatusCode != http.StatusNotFound {
		t.Fatalf("expected malformed access status %d, got %d", http.StatusNotFound, malformedAccess.StatusCode)
	}
	malformedRotation := requestBody(t, ownerServer, http.MethodPost, "/api/shares/rotate-token", "")
	defer malformedRotation.Body.Close()
	if malformedRotation.StatusCode != http.StatusNotFound {
		t.Fatalf("expected malformed rotation status %d, got %d", http.StatusNotFound, malformedRotation.StatusCode)
	}
	invalidUpdate := requestBody(t, ownerServer, http.MethodPatch, "/api/shares/"+pending.ID, `{"unknown":true}`)
	defer invalidUpdate.Body.Close()
	if invalidUpdate.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid update status %d, got %d", http.StatusBadRequest, invalidUpdate.StatusCode)
	}
	otherUpdate := requestBody(t, otherOwnerServer, http.MethodPatch, "/api/shares/"+pending.ID, `{"title":"Stolen"}`)
	defer otherUpdate.Body.Close()
	if otherUpdate.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed update status %d, got %d", http.StatusNotFound, otherUpdate.StatusCode)
	}
	otherRotation := requestBody(t, otherOwnerServer, http.MethodPost, "/api/shares/"+pending.ID+"/rotate-token", "")
	defer otherRotation.Body.Close()
	if otherRotation.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed rotation status %d, got %d", http.StatusNotFound, otherRotation.StatusCode)
	}
	otherAccess := requestBody(t, otherOwnerServer, http.MethodPut, "/api/shares/"+pending.ID+"/access", `{"status":"revoked"}`)
	defer otherAccess.Body.Close()
	if otherAccess.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed access status %d, got %d", http.StatusNotFound, otherAccess.StatusCode)
	}
}

func TestCreateShareRequiresAuthentication(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, shares.NewHandler(service, t.TempDir()))
	response := requestBody(t, server, http.MethodPost, "/api/shares", `{"files":[{"name":"file.txt","sizeBytes":1}]}`)
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.StatusCode)
	}
	listResponse := request(t, server, http.MethodGet, "/api/shares", "application/json")
	defer listResponse.Body.Close()
	if listResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected list status %d, got %d", http.StatusUnauthorized, listResponse.StatusCode)
	}
	rotateResponse := requestBody(t, server, http.MethodPost, "/api/shares/share-id/rotate-token", "")
	defer rotateResponse.Body.Close()
	if rotateResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected rotation status %d, got %d", http.StatusUnauthorized, rotateResponse.StatusCode)
	}
	accessResponse := requestBody(t, server, http.MethodPut, "/api/shares/share-id/access", `{"status":"revoked"}`)
	defer accessResponse.Body.Close()
	if accessResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected access status %d, got %d", http.StatusUnauthorized, accessResponse.StatusCode)
	}
	deleteResponse := requestBody(t, server, http.MethodDelete, "/api/shares/share-id", "")
	defer deleteResponse.Body.Close()
	if deleteResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected deletion status %d, got %d", http.StatusUnauthorized, deleteResponse.StatusCode)
	}
}

func TestOwnerDeletionImmediatelyMakesSharePrivateAndQueuesCleanup(t *testing.T) {
	db, service, ownerServer := shareTestServer(t, 1)
	pending, err := service.Create(context.Background(), 1, []shares.FileInput{{Name: "file.txt", ContentType: "text/plain", SizeBytes: 1}})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	var token string
	if err := db.QueryRow("SELECT public_token FROM shares WHERE id = ?", pending.ID).Scan(&token); err != nil {
		t.Fatalf("load public token: %v", err)
	}

	deleted := requestBody(t, ownerServer, http.MethodDelete, "/api/shares/"+pending.ID, "")
	defer deleted.Body.Close()
	if deleted.StatusCode != http.StatusAccepted {
		t.Fatalf("expected deletion status %d, got %d", http.StatusAccepted, deleted.StatusCode)
	}
	var cleanup shares.OwnerCleanup
	if err := json.NewDecoder(deleted.Body).Decode(&cleanup); err != nil {
		t.Fatalf("decode cleanup response: %v", err)
	}
	if cleanup.ID != pending.ID || cleanup.Status != shares.StatusCleanupPending {
		t.Fatalf("unexpected cleanup response: %#v", cleanup)
	}

	public := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+token, "application/json")
	defer public.Body.Close()
	if public.StatusCode != http.StatusNotFound {
		t.Fatalf("expected deleted public status %d, got %d", http.StatusNotFound, public.StatusCode)
	}
	deletedFile := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+token+"/files/file", "")
	defer deletedFile.Body.Close()
	deletedZIP := request(t, ownerServer, http.MethodGet, "/api/public/shares/"+token+"/download", "")
	defer deletedZIP.Body.Close()
	unknown := request(t, ownerServer, http.MethodGet, "/api/public/shares/unknown", "application/json")
	defer unknown.Body.Close()
	publicBody, _ := io.ReadAll(public.Body)
	fileBody, _ := io.ReadAll(deletedFile.Body)
	zipBody, _ := io.ReadAll(deletedZIP.Body)
	unknownBody, _ := io.ReadAll(unknown.Body)
	if deletedFile.StatusCode != http.StatusNotFound || deletedZIP.StatusCode != http.StatusNotFound ||
		!bytes.Equal(publicBody, unknownBody) || !bytes.Equal(fileBody, unknownBody) || !bytes.Equal(zipBody, unknownBody) {
		t.Fatalf("deleted public routes were distinguishable: page=%d file=%d zip=%d", public.StatusCode, deletedFile.StatusCode, deletedZIP.StatusCode)
	}
	detail := request(t, ownerServer, http.MethodGet, "/api/shares/"+pending.ID, "application/json")
	defer detail.Body.Close()
	var owner shares.OwnerShare
	if err := json.NewDecoder(detail.Body).Decode(&owner); err != nil {
		t.Fatalf("decode cleanup-pending share: %v", err)
	}
	if detail.StatusCode != http.StatusOK || owner.Status != shares.StatusCleanupPending {
		t.Fatalf("unexpected cleanup-pending detail: status=%d share=%#v", detail.StatusCode, owner)
	}

	update := requestBody(t, ownerServer, http.MethodPatch, "/api/shares/"+pending.ID, `{"title":"Keep it"}`)
	defer update.Body.Close()
	if update.StatusCode != http.StatusNotFound {
		t.Fatalf("expected deleted update status %d, got %d", http.StatusNotFound, update.StatusCode)
	}
	repeated := requestBody(t, ownerServer, http.MethodDelete, "/api/shares/"+pending.ID, "")
	defer repeated.Body.Close()
	if repeated.StatusCode != http.StatusAccepted {
		t.Fatalf("expected idempotent deletion status %d, got %d", http.StatusAccepted, repeated.StatusCode)
	}

	_, _, otherOwnerServer := shareTestServerWithDatabase(t, db, service, 2)
	otherDelete := requestBody(t, otherOwnerServer, http.MethodDelete, "/api/shares/"+pending.ID, "")
	defer otherDelete.Body.Close()
	if otherDelete.StatusCode != http.StatusNotFound {
		t.Fatalf("expected concealed deletion status %d, got %d", http.StatusNotFound, otherDelete.StatusCode)
	}
}

func TestPublicFileDownloadSupportsRangesAndSafeNames(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('share', 1, 'public-token', 'Files', 'active')`); err != nil {
		t.Fatalf("insert share: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES ('file-1', 1, 'share', 'stored-file', '../quarter "one".txt', 'text/plain', 10)
	`); err != nil {
		t.Fatalf("insert file: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
		VALUES ('file-2', 1, 'share', 'dot-file', '..', 'text/plain', 1)
	`); err != nil {
		t.Fatalf("insert dot file: %v", err)
	}
	uploadDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(uploadDirectory, "stored-file"), []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("write stored file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uploadDirectory, "dot-file"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write dot file: %v", err)
	}
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	server := httptest.NewServer(httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, shares.NewHandler(service, uploadDirectory)))
	t.Cleanup(server.Close)

	rangeRequest, err := http.NewRequest(http.MethodGet, server.URL+"/api/public/shares/public-token/files/file-1", nil)
	if err != nil {
		t.Fatalf("create range request: %v", err)
	}
	rangeRequest.Header.Set("Range", "bytes=2-5")
	response, err := server.Client().Do(rangeRequest)
	if err != nil {
		t.Fatalf("download range: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read range: %v", err)
	}
	if response.StatusCode != http.StatusPartialContent || string(body) != "2345" || response.Header.Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("unexpected range response: status=%d range=%q body=%q", response.StatusCode, response.Header.Get("Content-Range"), body)
	}
	mediaType, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
	if err != nil {
		t.Fatalf("parse content disposition: %v", err)
	}
	if mediaType != "attachment" || parameters["filename"] != `quarter "one".txt` {
		t.Fatalf("unsafe content disposition: %q", response.Header.Get("Content-Disposition"))
	}
	if response.Header.Get("Content-Type") != "application/octet-stream" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected download security headers: %v", response.Header)
	}

	head, err := http.NewRequest(http.MethodHead, server.URL+"/api/public/shares/public-token/files/file-1", nil)
	if err != nil {
		t.Fatalf("create head request: %v", err)
	}
	headResponse, err := server.Client().Do(head)
	if err != nil {
		t.Fatalf("head download: %v", err)
	}
	defer headResponse.Body.Close()
	headBody, err := io.ReadAll(headResponse.Body)
	if err != nil {
		t.Fatalf("read head response: %v", err)
	}
	if headResponse.StatusCode != http.StatusOK || len(headBody) != 0 || headResponse.ContentLength != 10 {
		t.Fatalf("unexpected head response: status=%d length=%d body=%q", headResponse.StatusCode, headResponse.ContentLength, headBody)
	}

	invalidRange, err := http.NewRequest(http.MethodGet, server.URL+"/api/public/shares/public-token/files/file-1", nil)
	if err != nil {
		t.Fatalf("create invalid range request: %v", err)
	}
	invalidRange.Header.Set("Range", "bytes=99-100")
	invalidResponse, err := server.Client().Do(invalidRange)
	if err != nil {
		t.Fatalf("download invalid range: %v", err)
	}
	defer invalidResponse.Body.Close()
	if invalidResponse.StatusCode != http.StatusRequestedRangeNotSatisfiable || invalidResponse.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected invalid range response: status=%d headers=%v", invalidResponse.StatusCode, invalidResponse.Header)
	}

	dotResponse := request(t, server.Config.Handler, http.MethodHead, "/api/public/shares/public-token/files/file-2", "")
	defer dotResponse.Body.Close()
	_, dotParameters, err := mime.ParseMediaType(dotResponse.Header.Get("Content-Disposition"))
	if err != nil {
		t.Fatalf("parse dot filename disposition: %v", err)
	}
	if dotParameters["filename"] != "download" {
		t.Fatalf("expected safe fallback filename, got %q", dotParameters["filename"])
	}
}

func TestPublicDownloadAllStreamsRootFilesWithUniqueNames(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (1, 'owner', 'owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shares (id, owner_id, public_token, title, status) VALUES ('share', 1, 'zip-token', 'Files', 'active')`); err != nil {
		t.Fatalf("insert share: %v", err)
	}
	files := []struct {
		id, storageKey, name, contents string
	}{
		{id: "file-1", storageKey: "stored-1", name: "photos/photo.jpg", contents: "first"},
		{id: "file-2", storageKey: "stored-2", name: "photo.jpg", contents: "second"},
		{id: "file-3", storageKey: "stored-3", name: "photo (2).jpg", contents: "third"},
	}
	uploadDirectory := t.TempDir()
	for _, file := range files {
		if _, err := db.Exec(`
			INSERT INTO files (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes)
			VALUES (?, 1, 'share', ?, ?, 'image/jpeg', ?)
		`, file.id, file.storageKey, file.name, len(file.contents)); err != nil {
			t.Fatalf("insert file: %v", err)
		}
		if err := os.WriteFile(filepath.Join(uploadDirectory, file.storageKey), []byte(file.contents), 0o600); err != nil {
			t.Fatalf("write stored file: %v", err)
		}
	}
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 3})
	handler := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, shares.NewHandler(service, uploadDirectory))
	response := request(t, handler, http.MethodGet, "/api/public/shares/zip-token/download", "application/zip")
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read ZIP response: %v", err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/zip" || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected ZIP response: status=%d headers=%v", response.StatusCode, response.Header)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("open ZIP response: %v", err)
	}
	wantNames := []string{"photo.jpg", "photo (2).jpg", "photo (2) (2).jpg"}
	gotNames := make([]string, len(archive.File))
	for index, entry := range archive.File {
		gotNames[index] = entry.Name
		if filepath.Base(entry.Name) != entry.Name {
			t.Fatalf("ZIP entry is not at archive root: %q", entry.Name)
		}
		reader, err := entry.Open()
		if err != nil {
			t.Fatalf("open ZIP entry: %v", err)
		}
		contents, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatalf("read ZIP entry: %v", err)
		}
		if string(contents) != files[index].contents {
			t.Fatalf("unexpected contents for %q: %q", entry.Name, contents)
		}
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("unexpected ZIP names: got %v want %v", gotNames, wantNames)
	}
	if matches, err := filepath.Glob(filepath.Join(uploadDirectory, "*.zip")); err != nil || len(matches) != 0 {
		t.Fatalf("download created temporary ZIP: matches=%v error=%v", matches, err)
	}
	head := request(t, handler, http.MethodHead, "/api/public/shares/zip-token/download", "application/zip")
	defer head.Body.Close()
	headBody, err := io.ReadAll(head.Body)
	if err != nil {
		t.Fatalf("read ZIP HEAD response: %v", err)
	}
	_, disposition, err := mime.ParseMediaType(head.Header.Get("Content-Disposition"))
	if err != nil {
		t.Fatalf("parse ZIP content disposition: %v", err)
	}
	if head.StatusCode != http.StatusOK || len(headBody) != 0 || disposition["filename"] != "shared-files.zip" {
		t.Fatalf("unexpected ZIP HEAD response: status=%d disposition=%v body=%q", head.StatusCode, disposition, headBody)
	}

	if err := os.Remove(filepath.Join(uploadDirectory, "stored-2")); err != nil {
		t.Fatalf("remove ZIP source: %v", err)
	}
	missing := request(t, handler, http.MethodGet, "/api/public/shares/zip-token/download", "application/zip")
	defer missing.Body.Close()
	missingBody, err := io.ReadAll(missing.Body)
	if err != nil {
		t.Fatalf("read missing-source response: %v", err)
	}
	if missing.StatusCode != http.StatusNotFound || bytes.HasPrefix(missingBody, []byte("PK")) {
		t.Fatalf("missing source emitted ZIP data: status=%d body=%q", missing.StatusCode, missingBody)
	}

	unknown := request(t, handler, http.MethodGet, "/api/public/shares/unknown/download", "application/zip")
	defer unknown.Body.Close()
	if unknown.StatusCode != http.StatusNotFound {
		t.Fatalf("expected unknown ZIP status %d, got %d", http.StatusNotFound, unknown.StatusCode)
	}
}

func TestHealth(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/health", "")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}

	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if body.Status != "ok" || body.Version != "test" {
		t.Fatalf("unexpected health response: %#v", body)
	}
}

func TestServesFrontendAsset(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/assets/app.js", "application/javascript")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
}

func TestFallsBackToSPAForBrowserRoute(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/settings", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
}

func TestMissingAPIIsNotHandledBySPA(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/missing", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, response.StatusCode)
	}
}

func TestCurrentUser(t *testing.T) {
	t.Parallel()

	response := request(t, testServer(), http.MethodGet, "/api/me", "application/json")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
	var user users.User
	if err := json.NewDecoder(response.Body).Decode(&user); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if user.Username != "developer" {
		t.Fatalf("unexpected user: %#v", user)
	}
}

func TestManagementRoutesRequireAuthentication(t *testing.T) {
	t.Parallel()

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
	response := request(t, server, http.MethodGet, "/api/me", "application/json")
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, response.StatusCode)
	}
}

func TestPublicShareRoutesDoNotRequireAuthentication(t *testing.T) {
	t.Parallel()

	server := httpserver.New(testFrontend(), "test", auth.RequireUser(auth.AuthentikResolver{}, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
	response := request(t, server, http.MethodGet, "/s/public-token", "text/html")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.StatusCode)
	}
	if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("public share page is missing privacy headers: %v", response.Header)
	}
}

func testServer() http.Handler {
	resolver := auth.DevelopmentResolver{Identity: users.Identity{
		ExternalID:  "dev-id",
		Username:    "developer",
		Email:       "developer@localhost",
		DisplayName: "Local Developer",
	}}
	return httpserver.New(testFrontend(), "test", auth.RequireUser(resolver, provisionerStub{}), http.NotFoundHandler(), emptyJSON, http.NotFoundHandler())
}

func shareTestServer(t *testing.T, ownerID int64) (*sql.DB, *shares.Service, http.Handler) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for id := int64(1); id <= 2; id++ {
		if _, err := db.Exec(`INSERT INTO users (id, external_id, username, email, display_name) VALUES (?, ?, ?, ?, ?)`, id, id, "user", "user@example.com", "User"); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	service := shares.New(db, shares.Limits{MaxFileSize: 10, MaxBatchSize: 20, MaxFiles: 2})
	return shareTestServerWithDatabase(t, db, service, ownerID)
}

func shareTestServerWithDatabase(t *testing.T, db *sql.DB, service *shares.Service, ownerID int64) (*sql.DB, *shares.Service, http.Handler) {
	t.Helper()
	resolver := auth.DevelopmentResolver{Identity: users.Identity{ExternalID: "test", Username: "test", Email: "test@example.com", DisplayName: "Test"}}
	authenticate := auth.RequireUser(resolver, provisionerStub{id: ownerID})
	server := httpserver.New(testFrontend(), "test", authenticate, http.NotFoundHandler(), emptyJSON, shares.NewHandler(service, t.TempDir()))
	return db, service, server
}

func emptyJSON(response http.ResponseWriter, _ *http.Request) {
	response.Header().Set("Content-Type", "application/json")
	_, _ = response.Write([]byte("{}"))
}

func testFrontend() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><title>Easy Media Share</title>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('ready')")},
	}
}

func request(t *testing.T, handler http.Handler, method, target, accept string) *http.Response {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(method, server.URL+target, nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}

	return response
}

func requestBody(t *testing.T, handler http.Handler, method, target, body string) *http.Response {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	req, err := http.NewRequest(method, server.URL+target, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	return response
}

type provisionerStub struct{ id int64 }

func (stub provisionerStub) Upsert(_ context.Context, identity users.Identity) (users.User, error) {
	id := int64(1)
	if stub.id != 0 {
		id = stub.id
	}
	return users.User{
		ID:          id,
		ExternalID:  identity.ExternalID,
		Username:    identity.Username,
		Email:       identity.Email,
		DisplayName: identity.DisplayName,
	}, nil
}
