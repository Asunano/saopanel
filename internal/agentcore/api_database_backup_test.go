package agentcore

// P4d-5b tests for the backup download route. Every case runs against the real
// approval fixture and a real file under state/backups/database, because the
// route's whole contract is which row, which file and which bytes.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
)

// addArchive writes one archive under state/backups/database and returns its
// absolute path: the only directory a download may serve.
func (fx *databaseWriteFixture) addArchive(t *testing.T, name string, body []byte) string {
	t.Helper()
	dir := filepath.Join(fx.root, "state", "backups", "database")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write archive %s: %v", name, err)
	}
	return path
}

// addArchiveBackup seeds one ready row that names path. The caller decides
// whether the file exists and where it lives, so a test can address each refusal.
func (fx *databaseWriteFixture) addArchiveBackup(t *testing.T, id, databaseID, path string) databaserepo.Backup {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	row, err := fx.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: id, DatabaseID: databaseID, Name: id, Path: path, State: databaserepo.BackupReady,
	})
	if err != nil {
		t.Fatalf("seed archive backup %s: %v", id, err)
	}
	return row
}

// addQueuedBackup seeds one row that has no archive yet.
func (fx *databaseWriteFixture) addQueuedBackup(t *testing.T, id, databaseID string) databaserepo.Backup {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	row, err := fx.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: id, DatabaseID: databaseID, Name: id, State: databaserepo.BackupQueued,
	})
	if err != nil {
		t.Fatalf("seed queued backup %s: %v", id, err)
	}
	return row
}

// newBackupByteFixture is the shared seed of both byte routes: one postgres
// server, one schema and one ready archive.
func newBackupByteFixture(t *testing.T, body []byte) (*databaseWriteFixture, string) {
	t.Helper()
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	path := fx.addArchive(t, "bk_dl.sql.gz", body)
	fx.addArchiveBackup(t, "bk_dl", "app", path)
	return fx, path
}

func TestAPIDatabaseBackupDownloadEndpoint(t *testing.T) {
	body := []byte("\x1f\x8b\x08\x00not-really-gzip-but-bytes")
	fx, _ := newBackupByteFixture(t, body)
	path := apiPathDatabaseBackups + "/bk_dl/download"

	// A download is a read: no approval header is presented and none is needed.
	rec := apiDo(t, fx.s, http.MethodGet, path, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("download = %d (%s)", rec.Code, rec.Body)
	}
	if !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("body = %q, want the archive bytes", rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != databaseArchiveGzip {
		t.Fatalf("Content-Type = %q, want %q", ct, databaseArchiveGzip)
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Fatalf("Content-Length = %q, want %d", cl, len(body))
	}
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment") || !strings.Contains(disposition, "bk_dl.sql.gz") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}

	// HEAD answers the same metadata and no body, which is what a client uses to
	// size a download before it starts one.
	rec = apiDo(t, fx.s, http.MethodHead, path, apiTestToken, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD = %d, body %d bytes", rec.Code, rec.Body.Len())
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Fatalf("HEAD Content-Length = %q, want %d", cl, len(body))
	}

	// The bearer gate runs before the route: no token is 401, not 404.
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec = httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}

func TestAPIDatabaseBackupDownloadRefusals(t *testing.T) {
	fx, good := newBackupByteFixture(t, []byte("dump"))
	base := apiPathDatabaseBackups

	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/missing/download", apiTestToken, ""),
		http.StatusNotFound, codeDatabaseBackupNotFound)

	// A row that is still queued names no file: 409, not an empty 200.
	fx.addQueuedBackup(t, "bk_queued", "app")
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/bk_queued/download", apiTestToken, ""),
		http.StatusConflict, codeDatabaseBackupNotReady)

	// A ready row whose path leaves the archive directory is refused even when
	// the file exists and is readable: the row does not choose what is served.
	outside := filepath.Join(fx.root, "state", "secrets", "bk_outside.sql.gz")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	fx.addArchiveBackup(t, "bk_outside", "app", outside)
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/bk_outside/download", apiTestToken, ""),
		http.StatusConflict, codeDatabaseBackupArchiveMissing)

	// A symlink planted in the archive directory must not become a read of its
	// target, which is why the guard resolves both sides.
	link := filepath.Join(fx.root, "state", "backups", "database", "bk_link.sql.gz")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatalf("symlink archive: %v", err)
	}
	fx.addArchiveBackup(t, "bk_link", "app", link)
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/bk_link/download", apiTestToken, ""),
		http.StatusConflict, codeDatabaseBackupArchiveMissing)

	// A ready row whose file was removed is the recoverable-but-gone case.
	if err := os.Remove(good); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/bk_dl/download", apiTestToken, ""),
		http.StatusConflict, codeDatabaseBackupArchiveMissing)

	// The path exists, the method does not.
	rec := apiDo(t, fx.s, http.MethodPost, base+"/bk_dl/download", apiTestToken, "")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow = %q, want %q", allow, "GET, HEAD")
	}

	// An unknown action under a backup id is a 404 on a claimed path.
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, base+"/bk_dl/export", apiTestToken, ""),
		http.StatusNotFound, "not_found")
}

func TestAPIDatabaseBackupDownloadUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	wantAPIError(t, apiDo(t, s, http.MethodGet,
		apiPathDatabaseBackups+"/bk_dl/download", apiTestToken, ""),
		http.StatusServiceUnavailable, codeDatabaseUnavailable)
}
