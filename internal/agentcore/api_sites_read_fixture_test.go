package agentcore

// P3a fixture for the child reads: real rows in the agent database plus the
// helpers every assertion shares. It is its own file so the tests stay inside
// the 400-line budget (lint-arch rule 8).

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// siteReadPaths is every child route the read surface serves. The 503 and 405
// tests walk it so a new route cannot be added without being covered.
var siteReadPaths = []string{
	apiPathSites + "/alpha/versions",
	apiPathSites + "/alpha/versions/1",
	apiPathSites + "/alpha/certificates",
	apiPathSites + "/alpha/backups",
	apiPathSites + "/alpha/backups/bak_a1",
	apiPathSitesTrash,
}

const (
	siteVersionInsertSQL = `INSERT INTO sp_site_versions
		(site_id, version, status, template, template_version, conf, sha256,
		 base_version, actor, tool, approval_id, note, created_at, committed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

	siteCertInsertSQL = `INSERT INTO sp_site_certificates
		(site_id, node_id, primary_domain, domains, status, not_before, not_after,
		 serial, fingerprint_sha256, last_error, issued_at, renewed_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`

	siteTrashInsertSQL = `INSERT INTO sp_site_trash
		(id, site_id, site_json, conf, sha256, version, deleted_at, expires_at,
		 restored_at, actor, tool, approval_id, note)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`
)

func ms(t time.Time) int64 { return t.UnixMilli() }

func msPtr(t time.Time) *int64 {
	v := t.UnixMilli()
	return &v
}

func strPtr(s string) *string { return &s }

func newSiteReadFixture(t *testing.T) *siteFixture {
	t.Helper()
	fx := newSiteFixture(t)
	fx.seedReads(t)
	return fx
}

// exec runs one fixture INSERT; a failure is a broken fixture, not a test
// assertion, so it fails the test immediately.
func (fx *siteFixture) exec(t *testing.T, what, query string, args ...any) {
	t.Helper()
	if _, err := fx.db.SQL().ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// seedReads adds three versions of alpha (current, superseded and pending so the
// ordering and the committed_at gap are both visible), one certificate for
// alpha and a pending one for beta, three backups plus one belonging to beta,
// and two trash rows (one restored).
func (fx *siteFixture) seedReads(t *testing.T) {
	t.Helper()
	created := siteTestCreated
	insertVersion := func(site string, version int, status, conf, sha, tool string,
		base int, approval, note *string, committed *int64) {
		fx.exec(t, fmt.Sprintf("insert version %s v%d", site, version), siteVersionInsertSQL,
			site, version, status, "static", 1, conf, sha, base, "local-admin", tool,
			approval, note, ms(created.Add(time.Duration(version)*time.Hour)), committed)
	}
	insertVersion("alpha", 1, "current", "server { listen 80; }", "sha256:v1",
		"site.create", 0, nil, strPtr("first import"), msPtr(created.Add(time.Minute)))
	insertVersion("alpha", 2, "superseded", "server { listen 80; #v2 }", "sha256:v2",
		"site.update", 1, strPtr("appr_2"), nil, msPtr(created.Add(61*time.Minute)))
	insertVersion("alpha", 3, "pending", "server { listen 80; #v3 }", "sha256:v3",
		"site.update", 2, strPtr("appr_3"), nil, nil)
	insertVersion("beta", 1, "current", "server { listen 80; #beta }", "sha256:b1",
		"site.create", 0, nil, nil, msPtr(created.Add(70*time.Minute)))

	notBefore := created.Add(-24 * time.Hour)
	notAfter := created.Add(89 * 24 * time.Hour)
	fx.exec(t, "insert certificate alpha", siteCertInsertSQL, "alpha", "n_test",
		"a.example.com", `["a.example.com","www.a.example.com"]`, "issued",
		ms(notBefore), ms(notAfter), "0A1B", "sha256:fp", nil,
		ms(notBefore), nil, ms(created.Add(5*time.Hour)))
	fx.exec(t, "insert certificate beta", siteCertInsertSQL, "beta", "n_test",
		"b.example.com", `["b.example.com"]`, "pending",
		nil, nil, nil, nil, strPtr("dns: NXDOMAIN"), nil, nil,
		ms(created.Add(6*time.Hour)))

	const backupSQL = `INSERT INTO sp_site_backups
		(id, site_id, node_id, state, path, size_bytes, sha256, config_sha256,
		 files_sha256, files_count, db_included, message, actor, tool, created_at,
		 finished_at, deleted_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	fx.exec(t, "insert backup a1", backupSQL, "bak_a1", "alpha", "n_test", "ready",
		"/srv/backups/alpha/bak_a1.tar.gz", 4096, "sha256:bak1", "sha256:cfg1",
		"sha256:files1", 12, 1, "", "local-admin", "site.backup",
		ms(created.Add(time.Hour)), ms(created.Add(65*time.Minute)), nil)
	fx.exec(t, "insert backup a2", backupSQL, "bak_a2", "alpha", "n_test", "error",
		"/srv/backups/alpha/bak_a2.tar.gz", 0, "", "", "", 0, 0, "tar failed",
		"local-admin", "site.backup", ms(created.Add(2*time.Hour)),
		ms(created.Add(121*time.Minute)), nil)
	fx.exec(t, "insert backup a3", backupSQL, "bak_a3", "alpha", "n_test", "deleted",
		"/srv/backups/alpha/bak_a3.tar.gz", 2048, "sha256:bak3", "", "", 3, 0, "",
		"local-admin", "site.backup", ms(created.Add(3*time.Hour)),
		ms(created.Add(3*time.Hour+time.Minute)), ms(created.Add(4*time.Hour)))
	fx.exec(t, "insert backup b1", backupSQL, "bak_b1", "beta", "n_test", "ready",
		"/srv/backups/beta/bak_b1.tar.gz", 512, "sha256:bakb1", "", "", 1, 0, "",
		"local-admin", "site.backup", ms(created.Add(5*time.Hour)), nil, nil)

	fx.exec(t, "insert trash 1", siteTrashInsertSQL, "trash_1", "blog",
		`{"id":"blog","resource_version":3}`, "server { #blog }", "sha256:trash1", 3,
		ms(created.Add(time.Hour)), ms(created.Add(30*24*time.Hour)), nil,
		strPtr("local-admin"), strPtr("sites.delete"), nil, strPtr("oops"))
	fx.exec(t, "insert trash 2", siteTrashInsertSQL, "trash_2", "shop",
		`{"id":"shop"}`, "server { #shop }", "sha256:trash2", 5,
		ms(created.Add(2*time.Hour)), ms(created.Add(30*24*time.Hour)),
		msPtr(created.Add(3*time.Hour)), nil, nil, nil, nil)
}

// siteReadGET is the one GET the happy-path assertions share.
func siteReadGET(t *testing.T, fx *siteFixture, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := apiDo(t, fx.s, http.MethodGet, path, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status = %d (%s)", path, rec.Code, rec.Body)
	}
	return rec
}

// apiDoWithHeader is the conditional GET used by every 304 assertion.
func apiDoWithHeader(t *testing.T, s *APIServer, path, etag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// assertSiteNotFound is the shared 404 assertion: the status and the stable
// code, so every child read proves the same failure shape.
func assertSiteNotFound(t *testing.T, fx *siteFixture, path, code string) {
	t.Helper()
	rec := apiDo(t, fx.s, http.MethodGet, path, apiTestToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("%s status = %d, want 404", path, rec.Code)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != code {
		t.Fatalf("%s envelope = %+v", path, env)
	}
}
