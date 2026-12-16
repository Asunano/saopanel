package agentcore

// P3c tests for POST /v1/sites/{id}/backups/{backup_id}/clone. The fixture is
// the backup create's: a real agent database, a real SiteManager whose nginx is
// /bin/true, and archives built by the real POST, so a clone is proved against
// bytes that exist.
//
// The happy path is two resources at once: the new site's row is 1/1 with its
// own rendered configuration and copied root, while the source site and archive
// stay untouched. The refusals cover a source/live id (409), an unknown,
// cross-site or not-ready backup (404/409), a malformed body or model (422), and
// a host that refuses the configuration (422 with the row and root removed).

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// siteBackupCloneFixture reuses the restore fixture's seeded-backup helper:
// both routes start from an archive the real POST produced.
type siteBackupCloneFixture struct {
	*siteBackupRestoreFixture
}

func newSiteBackupCloneFixture(t *testing.T) *siteBackupCloneFixture {
	t.Helper()
	return &siteBackupCloneFixture{
		siteBackupRestoreFixture: newSiteBackupRestoreFixture(t),
	}
}

// doClone sends the POST with the clone body. A nil body is sent as no bytes,
// which is how the empty-body case is told apart from a malformed one.
func (fx *siteBackupCloneFixture) doClone(t *testing.T, siteID, backupID string,
	body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	switch v := body.(type) {
	case nil:
	case []byte:
		raw = v
	default:
		var err error
		if raw, err = json.Marshal(v); err != nil {
			t.Fatalf("marshal clone body: %v", err)
		}
	}
	path := apiPathSites + "/" + siteID + "/" + siteRouteBackups + "/" +
		backupID + "/" + siteRouteClone
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_backup_clone_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// seedTLSBlog creates the source with every HTTPS flag on, so a clone proves
// the rendered file keeps the TLS shape instead of only copying a row.
func (fx *siteBackupCloneFixture) seedTLSBlog(t *testing.T) {
	t.Helper()
	body := siteCreateBody()
	body["tls"], body["force_https"], body["hsts"] = true, true, true
	rec := fx.post(t, body, true, "idem-site-backup-clone-seed")
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed create status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
}

// TestAPISiteBackupClone is the happy path: 201, a new 1/1 site, a re-rendered
// configuration that names the clone and keeps TLS, a copied root, and an
// untouched source.
func TestAPISiteBackupClone(t *testing.T) {
	fx := newSiteBackupCloneFixture(t)
	fx.seedTLSBlog(t)
	index := filepath.Join(fx.web, "blog", "index.html")
	if err := os.WriteFile(index, []byte("hello clone"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	backup := fx.createBackup(t, "blog")
	sourceConf, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf"))
	if err != nil {
		t.Fatalf("read source conf: %v", err)
	}

	rec := fx.doClone(t, "blog", backup.ID, map[string]any{
		"id": "blog-copy", "name": "Blog Copy",
		"domains": []string{"copy.example.com"},
	})
	out := assertSiteBackupCloneResult(t, fx, rec, index, sourceConf)
	if out.ID != "blog-copy" {
		t.Fatalf("cloned site = %+v", out)
	}

}

// assertSiteBackupCloneResult checks the 201 answer and the clone's three
// observable outcomes: the new row/ETag, the re-rendered TLS configuration, and
// the copied root next to an untouched source.
func assertSiteBackupCloneResult(t *testing.T, fx *siteBackupCloneFixture,
	rec *httptest.ResponseRecorder, index string, sourceConf []byte) agentapi.Site {
	t.Helper()
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.Site](t, envelopeOf(t, rec))
	if out.Name != "Blog Copy" || len(out.Domains) != 1 ||
		out.Domains[0] != "copy.example.com" {
		t.Fatalf("cloned site = %+v", out)
	}
	if out.Version != 1 || out.ConfigVersion != 1 || !out.TLS || !out.ForceHTTPS || !out.HSTS {
		t.Fatalf("version/tls = %+v, want 1/1 with the snapshot's flags", out)
	}
	if out.Root != filepath.Join(fx.web, "blog-copy") {
		t.Fatalf("root = %q, want the Normalize default", out.Root)
	}
	if out.ETag != `"site:blog-copy:1"` {
		t.Fatalf("etag = %q", out.ETag)
	}
	if got := rec.Header().Get("Location"); got != apiPathSites+"/blog-copy" {
		t.Fatalf("Location = %q", got)
	}
	conf, err := os.ReadFile(filepath.Join(fx.conf, "blog-copy.conf"))
	if err != nil {
		t.Fatalf("read clone conf: %v", err)
	}
	for _, want := range []string{
		"server_name copy.example.com;", "ssl_certificate ", "listen 443 ssl",
		"return 301 https://", "Strict-Transport-Security",
	} {
		if !strings.Contains(string(conf), want) {
			t.Fatalf("clone conf lacks %q:\n%s", want, conf)
		}
	}
	if got, err := os.ReadFile(filepath.Join(fx.web, "blog-copy", "index.html")); err != nil ||
		string(got) != "hello clone" {
		t.Fatalf("copied root file = %q/%v", got, err)
	}
	if got, err := os.ReadFile(index); err != nil || string(got) != "hello clone" {
		t.Fatalf("source root file = %q/%v, want it untouched", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf")); err != nil ||
		string(got) != string(sourceConf) {
		t.Fatalf("source conf = %q/%v, want it untouched", got, err)
	}
	if config, resource := fx.siteVersions(t, "blog-copy"); config != 1 || resource != 1 {
		t.Fatalf("clone versions = %d/%d, want 1/1", config, resource)
	}
	status, tool, base := fx.versionRow(t, "blog-copy", 1)
	if status != siterepo.StatusCurrent || tool != apiToolSitesBackupClone || base != 0 {
		t.Fatalf("clone version = %q/%q/%d, want current/clone/base 0", status, tool, base)
	}
	return out
}

// TestAPISiteBackupCloneDuplicateID covers both 409s: the source id, and any
// other live site id. Neither target may be overwritten.
func TestAPISiteBackupCloneDuplicateID(t *testing.T) {
	fx := newSiteBackupCloneFixture(t)
	fx.createBlog(t)
	shop := siteCreateBody()
	shop["id"], shop["name"] = "shop", "Shop"
	shop["domains"] = []string{"shop.example.com"}
	if rec := fx.post(t, shop, true, "idem-site-backup-clone-shop"); rec.Code != http.StatusCreated {
		t.Fatalf("seed shop status = %d (%s)", rec.Code, rec.Body)
	}
	backup := fx.createBackup(t, "blog")

	for _, tc := range []struct{ name, id, reason string }{
		{"source id", "blog", "source_site"},
		{"live id", "shop", "site_exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doClone(t, "blog", backup.ID, map[string]any{"id": tc.id})
			err := wantAPIError(t, rec, http.StatusConflict, codeAlreadyExists)
			if got := err.Details["reason"]; got != tc.reason {
				t.Fatalf("details.reason = %v, want %q", got, tc.reason)
			}
		})
	}
	if config, resource := fx.siteVersions(t, "shop"); config != 1 || resource != 1 {
		t.Fatalf("shop versions = %d/%d, want 1/1", config, resource)
	}
	if _, err := os.Stat(filepath.Join(fx.web, "blog-copy")); !os.IsNotExist(err) {
		t.Fatalf("clone root exists after refused ids: %v", err)
	}
}

// TestAPISiteBackupCloneBackupRefusals covers the archive gate: unknown and
// cross-site ids are one 404, a not-ready row is a 409 and a pruned archive is
// a 409, and none of them creates a site.
func TestAPISiteBackupCloneBackupRefusals(t *testing.T) {
	fx := newSiteBackupCloneFixture(t)
	fx.createBlog(t)
	shop := siteCreateBody()
	shop["id"], shop["name"] = "shop", "Shop"
	shop["domains"] = []string{"shop.example.com"}
	if rec := fx.post(t, shop, true, "idem-site-backup-clone-shop-2"); rec.Code != http.StatusCreated {
		t.Fatalf("seed shop status = %d (%s)", rec.Code, rec.Body)
	}
	other := fx.createBackup(t, "shop")
	backup := fx.createBackup(t, "blog")

	for _, tc := range []struct{ name, backupID string }{
		{"unknown", "bak_nope"},
		{"cross site", other.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doClone(t, "blog", tc.backupID, map[string]any{"id": "blog-copy"})
			wantAPIError(t, rec, http.StatusNotFound, "backup_not_found")
		})
	}
	if _, err := fx.db.SQL().Exec(
		`UPDATE sp_site_backups SET state = ? WHERE id = ?`,
		siterepo.BackupError, backup.ID); err != nil {
		t.Fatalf("mark not ready: %v", err)
	}
	rec := fx.doClone(t, "blog", backup.ID, map[string]any{"id": "blog-copy"})
	err := wantAPIError(t, rec, http.StatusConflict, codeSiteBackupNotReady)
	if got := err.Details["state"]; got != siterepo.BackupError {
		t.Fatalf("details.state = %v, want %q", got, siterepo.BackupError)
	}
	if _, err := fx.db.SQL().Exec(
		`UPDATE sp_site_backups SET state = ? WHERE id = ?`,
		siterepo.BackupReady, backup.ID); err != nil {
		t.Fatalf("mark ready: %v", err)
	}
	if err := os.Remove(backup.Path); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	rec = fx.doClone(t, "blog", backup.ID, map[string]any{"id": "blog-copy"})
	wantAPIError(t, rec, http.StatusConflict, codeSiteBackupNoArchive)
	if n := countCloneSites(t, fx); n != 0 {
		t.Fatalf("clone site rows = %d after refused archives, want 0", n)
	}
}

// countCloneSites counts rows named blog-copy: a refused clone must not leave
// a site behind.
func countCloneSites(t *testing.T, fx *siteBackupCloneFixture) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_sites WHERE id = 'blog-copy'`).Scan(&n); err != nil {
		t.Fatalf("count clone sites: %v", err)
	}
	return n
}

// TestAPISiteBackupCloneBadBody covers 422: the id is required and valid, the
// domains are hostnames, and the JSON itself must parse. Nothing is staged.
func TestAPISiteBackupCloneBadBody(t *testing.T) {
	fx := newSiteBackupCloneFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")

	for _, tc := range []struct {
		name string
		body any
		code string
	}{
		{"no body", nil, codeArgsInvalid},
		{"bad json", []byte("{"), codeArgsInvalid},
		{"no id", map[string]any{}, "id_required"},
		{"bad id", map[string]any{"id": "Bad ID"}, "id_invalid"},
		{"bad domain", map[string]any{"id": "blog-copy", "domains": []string{"not a domain"}},
			"domain_invalid"},
		{"root outside", map[string]any{"id": "blog-copy", "root": "/etc/nginx"},
			"root_outside_web_root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doClone(t, "blog", backup.ID, tc.body)
			wantAPIError(t, rec, http.StatusUnprocessableEntity, tc.code)
			if n := countCloneSites(t, fx); n != 0 {
				t.Fatalf("site rows = %d after refused body", n)
			}
		})
	}
}

// TestAPISiteBackupCloneApplyFailed is the 422 rollback: a host that refuses
// the rendered configuration records the pending version as failed, removes
// the site row and removes the root this call created, while the source and
// the archive stay intact.
func TestAPISiteBackupCloneApplyFailed(t *testing.T) {
	fx := newSiteBackupCloneFixture(t)
	fx.createBlog(t)
	if err := os.WriteFile(filepath.Join(fx.web, "blog", "index.html"),
		[]byte("hello clone"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	backup := fx.createBackup(t, "blog")
	fx.mgr.opts.NginxBin = "/bin/false"

	rec := fx.doClone(t, "blog", backup.ID, map[string]any{"id": "blog-copy"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "rollback_invalid")
	if n := countCloneSites(t, fx); n != 0 {
		t.Fatalf("clone site rows = %d after a refused apply, want 0", n)
	}
	var status string
	if err := fx.db.SQL().QueryRow(`SELECT status FROM sp_site_versions
		WHERE site_id = 'blog-copy' AND version = 1`).Scan(&status); err != nil {
		t.Fatalf("clone version row: %v", err)
	}
	if status != siterepo.StatusFailed {
		t.Fatalf("clone version status = %q, want failed", status)
	}
	if _, err := os.Stat(filepath.Join(fx.web, "blog-copy")); !os.IsNotExist(err) {
		t.Fatalf("clone root survived a refused apply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog-copy.conf")); !os.IsNotExist(err) {
		t.Fatalf("clone conf survived a refused apply: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(fx.web, "blog", "index.html")); err != nil ||
		string(got) != "hello clone" {
		t.Fatalf("source root = %q/%v, want it untouched", got, err)
	}
}

// TestAPISiteBackupCloneUnavailableAndMethod pins the fail-closed gate and the
// action's one method.
func TestAPISiteBackupCloneUnavailableAndMethod(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	path := apiPathSites + "/blog/backups/bak_1/" + siteRouteClone
	req := httptest.NewRequest(http.MethodPost, path,
		strings.NewReader(`{"id":"blog-copy"}`))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")

	fx := newSiteBackupCloneFixture(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, fx.s, method, path, fx.apiTok, "req_site_backup_clone_405")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405 (%s)", method, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != "POST" {
			t.Fatalf("%s Allow = %q", method, got)
		}
	}
}
