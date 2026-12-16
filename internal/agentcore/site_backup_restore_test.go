package agentcore

// P3c tests for POST /v1/sites/{id}/backups/{backup_id}/restore. The fixture is
// the backup create's: a real agent database, a real SiteManager whose nginx is
// /bin/true, and archives built by the real POST, so a restore is proved against
// bytes that exist.
//
// The happy path is one transaction with two visible outcomes: the configuration
// file and the root files are the archived ones again, and the site row moved by
// exactly one version. The refusals are the rest of the route: an unknown,
// cross-site or retired backup is a 404, a not-ready row is a 409, a missing
// archive is a 409, a missing or wrong confirm is a 422, and a host that refuses
// the configuration is a 422 that leaves the old configuration serving.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteBackupRestoreFixture struct {
	*siteBackupFixture
}

func newSiteBackupRestoreFixture(t *testing.T) *siteBackupRestoreFixture {
	t.Helper()
	return &siteBackupRestoreFixture{siteBackupFixture: newSiteBackupFixture(t)}
}

// createBackup builds one real archive through the POST and returns its row, so
// a restore test starts from the state a panel would.
func (fx *siteBackupRestoreFixture) createBackup(t *testing.T, siteID string) agentapi.SiteBackup {
	t.Helper()
	rec := fx.doBackup(t, siteID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed backup status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	return dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
}

// doRestore sends the POST. body is sent verbatim when non-nil, which is how a
// missing confirmation is told apart from a wrong one.
func (fx *siteBackupRestoreFixture) doRestore(t *testing.T, siteID, backupID string,
	body []byte) *httptest.ResponseRecorder {
	t.Helper()
	path := apiPathSites + "/" + siteID + "/" + siteRouteBackups + "/" + backupID +
		"/" + siteRouteRestore
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(http.MethodPost, path, nil)
	} else {
		req = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	}
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_backup_restore_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// confirmBody is the §4.7 body of a destructive call.
func confirmBody(backupID string) []byte {
	return []byte(`{"confirm":"` + backupID + `"}`)
}

// siteVersions reads the two counters a restore moves.
func (fx *siteBackupRestoreFixture) siteVersions(t *testing.T, id string) (int, int) {
	t.Helper()
	var config, resource int
	if err := fx.db.SQL().QueryRow(
		`SELECT version, resource_version FROM sp_sites WHERE id = ?`, id).Scan(
		&config, &resource); err != nil {
		t.Fatalf("site versions %s: %v", id, err)
	}
	return config, resource
}

// versionRow reads the stored version a restore committed.
func (fx *siteBackupRestoreFixture) versionRow(t *testing.T, id string,
	version int) (status, tool string, base int) {
	t.Helper()
	if err := fx.db.SQL().QueryRow(
		`SELECT status, tool, base_version FROM sp_site_versions
		  WHERE site_id = ? AND version = ?`, id, version).Scan(
		&status, &tool, &base); err != nil {
		t.Fatalf("version row %s/%d: %v", id, version, err)
	}
	return status, tool, base
}

// TestAPISiteBackupRestore is the whole happy path: the archived configuration
// and root files are back, a file the backup did not contain survives, and the
// site row moved by one version with a committed version row behind it.
func TestAPISiteBackupRestore(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	root := filepath.Join(fx.web, "blog")
	index := filepath.Join(root, "index.html")
	if err := os.WriteFile(index, []byte("hello v1"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	backup := fx.createBackup(t, "blog")
	archivedConf := fx.backupRow(t, backup.ID).conf
	confPath := filepath.Join(fx.conf, "blog.conf")
	if err := os.WriteFile(confPath, []byte("# changed after the backup\n"), 0o644); err != nil {
		t.Fatalf("rewrite conf: %v", err)
	}
	if err := os.WriteFile(index, []byte("broken"), 0o644); err != nil {
		t.Fatalf("rewrite index: %v", err)
	}
	extra := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(extra, []byte("keep me"), 0o644); err != nil {
		t.Fatalf("write extra: %v", err)
	}

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.Site](t, envelopeOf(t, rec))
	if out.Version != 2 || out.ConfigVersion != 2 || out.ID != "blog" {
		t.Fatalf("restored site = %+v, want version/config 2", out)
	}
	if got := rec.Header().Get("ETag"); got != `"site:blog:2"` {
		t.Fatalf("etag = %q, want %q", got, `"site:blog:2"`)
	}
	conf, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read restored conf: %v", err)
	}
	if string(conf) != archivedConf {
		t.Fatalf("conf = %q, want the archived bytes", conf)
	}
	body, err := os.ReadFile(index)
	if err != nil {
		t.Fatalf("read restored index: %v", err)
	}
	if string(body) != "hello v1" {
		t.Fatalf("index = %q, want %q", body, "hello v1")
	}
	if kept, err := os.ReadFile(extra); err != nil || string(kept) != "keep me" {
		t.Fatalf("file the backup did not contain = %q/%v, want it kept", kept, err)
	}
	if config, resource := fx.siteVersions(t, "blog"); config != 2 || resource != 2 {
		t.Fatalf("site versions = %d/%d, want 2/2", config, resource)
	}
	status, tool, base := fx.versionRow(t, "blog", 2)
	if status != siterepo.StatusCurrent || tool != apiToolSitesBackupRestore || base != 1 {
		t.Fatalf("version 2 = %q/%q/%d, want current/restore/base 1",
			status, tool, base)
	}
}

// TestAPISiteBackupRestoreUnknownAndCrossSite covers the 404 that hides other
// sites: an unknown id and a backup of another site answer the same code, and
// neither the site nor the other site's backup changes.
func TestAPISiteBackupRestoreUnknownAndCrossSite(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	shop := siteCreateBody()
	shop["id"] = "shop"
	shop["name"] = "Shop"
	shop["domains"] = []string{"shop.example.com"}
	if rec := fx.post(t, shop, true, "idem-site-backup-restore-shop"); rec.Code != http.StatusCreated {
		t.Fatalf("seed shop status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	other := fx.createBackup(t, "shop")

	for _, tc := range []struct{ name, backupID string }{
		{"unknown", "bak_nope"},
		{"other site", other.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doRestore(t, "blog", tc.backupID, confirmBody(tc.backupID))
			wantAPIError(t, rec, http.StatusNotFound, "backup_not_found")
			if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
				t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
			}
		})
	}
}

// TestAPISiteBackupRestoreNotReady covers the 409: a row that exists but is not
// ready cannot be restored, and the row keeps its state.
func TestAPISiteBackupRestoreNotReady(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	if _, err := fx.db.SQL().Exec(
		`UPDATE sp_site_backups SET state = ? WHERE id = ?`,
		siterepo.BackupError, backup.ID); err != nil {
		t.Fatalf("mark not ready: %v", err)
	}
	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	err := wantAPIError(t, rec, http.StatusConflict, codeSiteBackupNotReady)
	if got := err.Details["state"]; got != siterepo.BackupError {
		t.Fatalf("details.state = %v, want %q", got, siterepo.BackupError)
	}
	if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
		t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
	}
}

// TestAPISiteBackupRestoreArchiveMissing: a ready row whose archive an operator
// pruned answers 409 backup_archive_missing, not a 500 and not a silent success.
func TestAPISiteBackupRestoreArchiveMissing(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	if err := os.Remove(backup.Path); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	wantAPIError(t, rec, http.StatusConflict, codeSiteBackupNoArchive)
	if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
		t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
	}
}

// TestAPISiteBackupRestoreConfirm covers §4.7: the body must name the backup,
// and a missing or wrong value is a 422 that leaves the site at version 1.
func TestAPISiteBackupRestoreConfirm(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")

	for _, tc := range []struct {
		name   string
		body   []byte
		reason string
	}{
		{"no body", nil, "confirm_required"},
		{"empty object", []byte(`{}`), "confirm_required"},
		{"empty confirm", []byte(`{"confirm":""}`), "confirm_required"},
		{"wrong id", confirmBody("bak_other"), "confirm_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doRestore(t, "blog", backup.ID, tc.body)
			err := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
			if got := err.Details["reason"]; got != tc.reason {
				t.Fatalf("details.reason = %v, want %q", got, tc.reason)
			}
			if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
				t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
			}
		})
	}
}

// TestAPISiteBackupRestoreApplyFailed is the 422 path: a host that refuses the
// archived configuration leaves the old file back on disk, records the pending
// version as failed, and does not move the site row. /bin/false fails both the
// archived file and the restored one, so the apply reports rollback_invalid —
// the strongest form of "the host refused this", and still a 422.
func TestAPISiteBackupRestoreApplyFailed(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	confPath := filepath.Join(fx.conf, "blog.conf")
	current := []byte("# still serving\n")
	if err := os.WriteFile(confPath, current, 0o644); err != nil {
		t.Fatalf("rewrite conf: %v", err)
	}
	fx.mgr.opts.NginxBin = "/bin/false"

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "rollback_invalid")
	if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
		t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
	}
	if status, _, _ := fx.versionRow(t, "blog", 2); status != siterepo.StatusFailed {
		t.Fatalf("version 2 status = %q, want failed", status)
	}
	if got, err := os.ReadFile(confPath); err != nil || string(got) != string(current) {
		t.Fatalf("conf after refused apply = %q/%v, want the old bytes", got, err)
	}
}

// TestAPISiteBackupRestoreUnavailable is the fail-closed gate: a server without
// the agent database cannot restore anything.
func TestAPISiteBackupRestoreUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	path := apiPathSites + "/blog/backups/bak_1/" + siteRouteRestore
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(confirmBody("bak_1")))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}

// TestAPISiteBackupRestoreMethodNotAllowed pins the action's method set: POST is
// the only verb the restore path has.
func TestAPISiteBackupRestoreMethodNotAllowed(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	path := apiPathSites + "/blog/" + siteRouteBackups + "/bak_1/" + siteRouteRestore
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		rec := apiDo(t, fx.s, method, path, apiTestToken, "req_site_backup_restore_405")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405 (%s)", method, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != "POST" {
			t.Fatalf("%s Allow = %q", method, got)
		}
	}
}

// TestAPISiteBackupRestoreKeepsLiveSymlink is the root-agent guard: a symlink
// that appeared under the live root after the backup is not followed, so the
// file it points at outside the site keeps its bytes.
func TestAPISiteBackupRestoreKeepsLiveSymlink(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	root := filepath.Join(fx.web, "blog")
	index := filepath.Join(root, "index.html")
	if err := os.WriteFile(index, []byte("hello v1"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	backup := fx.createBackup(t, "blog")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("untouched"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Remove(index); err != nil {
		t.Fatalf("remove index: %v", err)
	}
	if err := os.Symlink(outside, index); err != nil {
		t.Fatalf("symlink index: %v", err)
	}

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "untouched" {
		t.Fatalf("file outside the root = %q/%v, want it untouched", got, err)
	}
	if info, err := os.Lstat(index); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("live symlink = %v/%v, want it left in place", info, err)
	}
}
