package agentcore

// P3c tests for POST /v1/sites/{id}/backups. The fixture is P3b-3's: a real
// agent database plus a real SiteManager whose nginx is /bin/true and whose
// directories live under t.TempDir(), so every archive assertion reads real
// bytes and nothing touches the host's state/backups.
//
// Each test seeds its site through POST /v1/sites, because the backup reads the
// current version row, the rendered conf file and the root a real create left.

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

type siteBackupFixture struct {
	*siteCreateFixture
	base string // the agent root the backup layout is derived from
}

func newSiteBackupFixture(t *testing.T) *siteBackupFixture {
	t.Helper()
	fx := &siteBackupFixture{siteCreateFixture: newSiteCreateFixture(t)}
	// <base>/state/site-conf is the manager's ConfDir; two levels up is the
	// root that must contain state/work and state/backups.
	fx.base = filepath.Dir(filepath.Dir(fx.conf))
	fx.s.agent.opts.Root = fx.base
	return fx
}

func (fx *siteBackupFixture) createBlog(t *testing.T) {
	t.Helper()
	rec := fx.post(t, siteCreateBody(), true, "idem-site-backup-seed")
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed create status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
}

// doBackup sends the POST. The route has no required body and this round does
// not read one, so nil is the exact request the panel will send.
func (fx *siteBackupFixture) doBackup(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, apiPathSites+"/"+id+"/backups", nil)
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_backup_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

func (fx *siteBackupFixture) backupDir(id string) string {
	return filepath.Join(fx.base, "state", "backups", id)
}

// siteBackupRow is the stored row, read in column order.
type siteBackupRow struct {
	state, path, siteJSON, conf, sha, configSHA, message, actor, tool string
	size, files                                                       int64
	dbIncluded                                                        int
	created, finished                                                 int64
}

func (fx *siteBackupFixture) backupRow(t *testing.T, id string) siteBackupRow {
	t.Helper()
	var row siteBackupRow
	err := fx.db.SQL().QueryRow(`SELECT state, path, site_json, conf, size_bytes,
		sha256, config_sha256, files_count, db_included, message, actor, tool,
		created_at, finished_at FROM sp_site_backups WHERE id = ?`, id).Scan(
		&row.state, &row.path, &row.siteJSON, &row.conf, &row.size, &row.sha,
		&row.configSHA, &row.files, &row.dbIncluded, &row.message, &row.actor,
		&row.tool, &row.created, &row.finished)
	if err != nil {
		t.Fatalf("backup row %s: %v", id, err)
	}
	return row
}

// TestAPISiteBackupCreate is the whole happy path: 201, a ready row, a 0600
// archive under state/backups, and both sources inside it with matching hashes.
func TestAPISiteBackupCreate(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	marker := filepath.Join(fx.web, "blog", "index.html")
	if err := os.WriteFile(marker, []byte("hello backup"), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	conf, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf"))
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}

	rec := fx.doBackup(t, "blog")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	if !strings.HasPrefix(out.ID, "bak_") || out.SiteID != "blog" {
		t.Fatalf("backup = %+v", out)
	}
	if out.Path != filepath.Join(fx.backupDir("blog"), out.ID+".tar.gz") {
		t.Fatalf("path = %q", out.Path)
	}
	if out.State != siterepo.BackupReady || out.DBIncluded || out.Message != "" {
		t.Fatalf("state/db/message = %+v", out)
	}
	if out.SizeBytes <= 0 || out.FilesCount != 2 {
		t.Fatalf("size/files = %d/%d, want a positive size and 2 files", out.SizeBytes, out.FilesCount)
	}
	if out.ConfigSHA256 != site.SHA256Hex(string(conf)) {
		t.Fatalf("config sha = %q, want the conf digest", out.ConfigSHA256)
	}
	if out.Actor != apiLocalAdminActor || out.Tool != apiToolSitesBackup {
		t.Fatalf("actor/tool = %q/%q", out.Actor, out.Tool)
	}
	if got := rec.Header().Get("Location"); got != apiPathSites+"/blog/backups/"+out.ID {
		t.Fatalf("Location = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != out.ETag {
		t.Fatalf("ETag header = %q, body = %q", got, out.ETag)
	}
	assertSiteBackupFile(t, fx, out)
	assertSiteBackupEntries(t, out, string(conf))
	assertSiteBackupRow(t, fx, out, string(conf))
}

// assertSiteBackupFile checks the archive's location, mode, size and digest.
func assertSiteBackupFile(t *testing.T, fx *siteBackupFixture, out agentapi.SiteBackup) {
	t.Helper()
	info, err := os.Stat(out.Path)
	if err != nil {
		t.Fatalf("archive %s: %v", out.Path, err)
	}
	if info.Mode().Perm() != siteBackupFileMode || info.Size() != out.SizeBytes {
		t.Fatalf("archive mode/size = %v/%d, want %v/%d",
			info.Mode().Perm(), info.Size(), siteBackupFileMode, out.SizeBytes)
	}
	dir, err := os.Stat(fx.backupDir("blog"))
	if err != nil {
		t.Fatalf("backup dir: %v", err)
	}
	if dir.Mode().Perm() != siteBackupDirMode {
		t.Fatalf("backup dir mode = %v, want %v", dir.Mode().Perm(), siteBackupDirMode)
	}
	if got := siteBackupDigest(t, out.Path); got != out.SHA256 {
		t.Fatalf("archive sha = %q, row %q", got, out.SHA256)
	}
}

// assertSiteBackupEntries checks the bundle contains the live conf and root.
func assertSiteBackupEntries(t *testing.T, out agentapi.SiteBackup, conf string) {
	t.Helper()
	entries := tarGzEntries(t, out.Path)
	if string(entries["site.conf"]) != conf {
		t.Fatalf("site.conf in archive = %q, want the rendered conf", entries["site.conf"])
	}
	if string(entries["root/index.html"]) != "hello backup" {
		t.Fatalf("root/index.html = %q", entries["root/index.html"])
	}
}

// assertSiteBackupRow checks the stored row is ready and describes the bytes.
func assertSiteBackupRow(t *testing.T, fx *siteBackupFixture, out agentapi.SiteBackup, conf string) {
	t.Helper()
	row := fx.backupRow(t, out.ID)
	if row.state != siterepo.BackupReady || row.dbIncluded != 0 {
		t.Fatalf("row state/db = %q/%d", row.state, row.dbIncluded)
	}
	if row.conf != conf || row.configSHA != site.SHA256Hex(conf) {
		t.Fatalf("row conf/sha = %q/%q", row.conf, row.configSHA)
	}
	if row.path != out.Path || row.size != out.SizeBytes || row.sha != out.SHA256 {
		t.Fatalf("row file = %+v", row)
	}
	if row.files != int64(out.FilesCount) || row.actor != apiLocalAdminActor ||
		row.tool != apiToolSitesBackup || row.message != "" {
		t.Fatalf("row metadata = %+v", row)
	}
	if !strings.Contains(row.siteJSON, `"id":"blog"`) {
		t.Fatalf("site_json = %q", row.siteJSON)
	}
	if row.finished < row.created {
		t.Fatalf("finished_at %d before created_at %d", row.finished, row.created)
	}
}

// TestAPISiteBackupCreateWithoutRoot records the documented degradation: no
// root, no error — the bundle is the configuration and message says so.
func TestAPISiteBackupCreateWithoutRoot(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	if err := os.RemoveAll(filepath.Join(fx.web, "blog")); err != nil {
		t.Fatalf("remove root: %v", err)
	}

	rec := fx.doBackup(t, "blog")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	if !strings.Contains(out.Message, "configuration only") || out.FilesCount != 1 {
		t.Fatalf("out = %+v, want a conf-only backup with a message", out)
	}
	entries := tarGzEntries(t, out.Path)
	if _, ok := entries["site.conf"]; !ok {
		t.Fatalf("archive has no site.conf: %v", entries)
	}
	for name := range entries {
		if strings.HasPrefix(name, siteBackupRootName) {
			t.Fatalf("archive contains root entry %q without a root", name)
		}
	}
}

// TestAPISiteBackupCreateNotFound is the parent gate: no row, no archive
// directory, no partial file.
func TestAPISiteBackupCreateNotFound(t *testing.T) {
	fx := newSiteBackupFixture(t)
	wantAPIError(t, fx.doBackup(t, "nope"), http.StatusNotFound, "site_not_found")
	if _, err := os.Stat(fx.backupDir("nope")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup dir for an unknown site exists: %v", err)
	}
}

// TestAPISiteBackupCreateUnavailable is the fail-closed gate: a server without
// the agent database cannot record a backup, so it must not build one.
func TestAPISiteBackupCreateUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	req := httptest.NewRequest(http.MethodPost, apiPathSites+"/blog/backups", nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}

// TestAPISiteBackupCreateMethodNotAllowed pins the route's method set: the
// collection read and the create POST are the only meanings it has.
func TestAPISiteBackupCreateMethodNotAllowed(t *testing.T) {
	fx := newSiteBackupFixture(t)
	rec := apiDo(t, fx.s, http.MethodPut, apiPathSites+"/blog/backups", apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD, POST" {
		t.Fatalf("Allow = %q, want %q", got, "GET, HEAD, POST")
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
		t.Fatalf("envelope = %+v", env)
	}
}

// TestAPISiteBackupCreateConfMissing keeps a broken agent state honest: a row
// whose rendered file is gone cannot produce a configuration backup.
func TestAPISiteBackupCreateConfMissing(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	if err := os.Remove(filepath.Join(fx.conf, "blog.conf")); err != nil {
		t.Fatalf("remove conf: %v", err)
	}
	rec := fx.doBackup(t, "blog")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
	}
	if _, err := os.Stat(fx.backupDir("blog")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup dir exists after a refused backup: %v", err)
	}
}

// siteBackupDigest is the archive digest the row stores.
func siteBackupDigest(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// tarGzEntries reads every entry of the bundle into memory. The fixtures are
// tiny; a backup test that needs streaming would be testing tar, not the route.
func tarGzEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip %s: %v", path, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	out := make(map[string]string, 8)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar %s: %v", path, err)
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("tar entry %s: %v", hdr.Name, err)
		}
		out[strings.TrimSuffix(hdr.Name, "/")] = string(raw)
	}
	return out
}
