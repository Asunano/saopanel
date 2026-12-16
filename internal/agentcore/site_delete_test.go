package agentcore

// P3b-6 tests for DELETE /v1/sites/{id}. The fixture is P3b-3/P3b-4's: a real
// agent database plus a real SiteManager whose nginx is /bin/true, so the delete
// runs its trash row, its archive and its row deletion against real files in a
// temp tree and never touches the host's nginx or state directory.
//
// Every test seeds its site through POST /v1/sites, because a delete starts from
// a row, a current version and a configuration file a real create wrote.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteDeleteFixture struct{ *siteUpdateFixture }

func newSiteDeleteFixture(t *testing.T) *siteDeleteFixture {
	t.Helper()
	fx := &siteDeleteFixture{siteUpdateFixture: newSiteUpdateFixture(t)}
	// The trash lives under the fixture root, never the host's state
	// directory: a test that archives a site must not write /var/lib.
	base := filepath.Dir(filepath.Dir(fx.conf))
	fx.mgr.opts.TrashDir = filepath.Join(base, "state", "site-trash")
	return fx
}

// doDelete sends one DELETE with the auth header, the optional precondition and
// the optional idempotency key. body nil sends no body at all.
func (fx *siteDeleteFixture) doDelete(t *testing.T, path string, body any,
	ifMatch, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, path, nil)
	if body != nil {
		req = httptest.NewRequest(http.MethodDelete, path,
			bytes.NewReader(jsonBytes(t, body)))
	}
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_delete_01")
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// archiveBlog deletes the seeded blog through the API and returns the trash
// handle the caller was given. Every later assertion starts from that answer.
func (fx *siteDeleteFixture) archiveBlog(t *testing.T) agentapi.SiteDeleteResult {
	t.Helper()
	rec := fx.doDelete(t, apiPathSites+"/blog",
		map[string]any{"confirm": "blog", "expected_version": 1}, `"site:blog:1"`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.SiteDeleteResult](t, envelopeOf(t, rec))
}

func (fx *siteDeleteFixture) siteCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_sites WHERE id = ?`, id).Scan(&n); err != nil {
		t.Fatalf("count sites %s: %v", id, err)
	}
	return n
}

func (fx *siteDeleteFixture) versionCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_versions WHERE site_id = ?`, id).Scan(&n); err != nil {
		t.Fatalf("count versions %s: %v", id, err)
	}
	return n
}

func (fx *siteDeleteFixture) trashCount(t *testing.T, siteID string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_trash WHERE site_id = ?`, siteID).Scan(&n); err != nil {
		t.Fatalf("count trash %s: %v", siteID, err)
	}
	return n
}

// trashFiles lists the configuration files the archive left for one site.
func (fx *siteDeleteFixture) trashFiles(t *testing.T, id string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(fx.mgr.opts.TrashDir, id+".*.conf"))
	if err != nil {
		t.Fatalf("glob trash %s: %v", id, err)
	}
	return files
}

// bindDatabase seeds one binding through the repository: the subject here is
// the delete's cleanup, and the binding route's own tests cover how a row is
// written. No database row is needed — the link's only checked parent is the
// site (the node schema has no foreign key).
func (fx *siteDeleteFixture) bindDatabase(t *testing.T, siteID, databaseID string) {
	t.Helper()
	if err := siterepo.New(fx.db.SQL(), fx.s.agent.NodeID(), nil).
		BindSiteDatabase(context.Background(), siteID, databaseID, "pg-main", ""); err != nil {
		t.Fatalf("seed binding %s/%s: %v", siteID, databaseID, err)
	}
}

func (fx *siteDeleteFixture) bindingCount(t *testing.T, siteID string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_databases WHERE site_id = ?`, siteID).Scan(&n); err != nil {
		t.Fatalf("count bindings of %s: %v", siteID, err)
	}
	return n
}

// TestAPISiteDeleteArchivesTheSite is the whole contract of §7.4: the row is
// gone, the configuration is in the trash, the version history survives and the
// web root — the operator's data — is exactly where it was.
func TestAPISiteDeleteArchivesTheSite(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	marker := filepath.Join(fx.web, "blog", "index.html")
	if err := os.WriteFile(marker, []byte("site content"), 0o644); err != nil {
		t.Fatalf("seed web root: %v", err)
	}
	confBefore := fx.confFile(t, "blog")
	out := fx.archiveBlog(t)

	if !strings.HasPrefix(out.TrashID, "trash_") || out.SiteID != "blog" {
		t.Fatalf("delete answer = %+v", out)
	}
	if want := siteTrashETag(out.TrashID, 1); out.ETag != want {
		t.Fatalf("etag = %q, want %q", out.ETag, want)
	}
	if want := apiTestNow.AddDate(0, 0, siterepo.MaxTrashDays); !out.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", out.ExpiresAt, want)
	}
	assertSiteDeleteRows(t, fx, out, confBefore)
	assertSiteDeleteDisk(t, fx, out, confBefore, marker)
}

// assertSiteDeleteRows checks the two database halves: the site row and its
// history, and the trash row the delete recorded.
func assertSiteDeleteRows(t *testing.T, fx *siteDeleteFixture,
	out agentapi.SiteDeleteResult, confBefore string) {
	t.Helper()
	if n := fx.siteCount(t, "blog"); n != 0 {
		t.Fatalf("site rows after delete = %d, want 0", n)
	}
	if n := fx.versionCount(t, "blog"); n != 1 {
		t.Fatalf("version rows after delete = %d, want the history kept", n)
	}
	if n := fx.trashCount(t, "blog"); n != 1 {
		t.Fatalf("trash rows after delete = %d, want 1", n)
	}
	var (
		siteJSON, conf, sha, tool, actor string
		version                          int
	)
	if err := fx.db.SQL().QueryRow(
		`SELECT site_json, conf, sha256, version, actor, tool
		   FROM sp_site_trash WHERE id = ?`, out.TrashID).
		Scan(&siteJSON, &conf, &sha, &version, &actor, &tool); err != nil {
		t.Fatalf("trash row: %v", err)
	}
	if conf != confBefore || sha != siterepo.ContentSHA256(confBefore) || version != 1 {
		t.Fatalf("trash payload version=%d sha=%q conf=%d bytes", version, sha, len(conf))
	}
	if actor != apiLocalAdminActor || tool != apiToolSitesDelete {
		t.Fatalf("trash provenance = %q/%q", actor, tool)
	}
	var snapshot agentapi.Site
	if err := json.Unmarshal([]byte(siteJSON), &snapshot); err != nil {
		t.Fatalf("site_json is not the wire Site: %v", err)
	}
	if snapshot.ID != "blog" || snapshot.Version != 1 || snapshot.Root != filepath.Join(fx.web, "blog") {
		t.Fatalf("site_json = %+v", snapshot)
	}
}

// assertSiteDeleteDisk checks the host half: the file moved into the trash
// byte for byte, and the web root kept its content.
func assertSiteDeleteDisk(t *testing.T, fx *siteDeleteFixture,
	out agentapi.SiteDeleteResult, confBefore, marker string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("the site file is still in site-conf: %v", err)
	}
	files := fx.trashFiles(t, "blog")
	if len(files) != 1 {
		t.Fatalf("trashed files = %v, want exactly one", files)
	}
	moved, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read trashed conf: %v", err)
	}
	if string(moved) != confBefore {
		t.Fatal("the trashed file is not the configuration that was serving")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the delete removed web root content: %v", err)
	}
}

// TestAPISiteDeleteRollsBackWhenArchiveFails: nginx refuses the configuration
// without the site. Archive puts the file back, the handler removes the trash
// row, and the site keeps existing and serving — a refused delete is not a
// half-deleted site.
func TestAPISiteDeleteRollsBackWhenArchiveFails(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	confPath := filepath.Join(fx.conf, "blog.conf")
	before, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}

	// The first -t (without the site) fails, the second (after Archive put the
	// file back) succeeds: exactly the host that refuses to stop serving a
	// site it still has a row for.
	calls := 0
	fx.mgr.run = func(_ context.Context, _ string, _ []string, _ io.Writer) error {
		calls++
		if calls == 1 {
			return errors.New("nginx: [emerg] unknown directive in the remaining configuration")
		}
		return nil
	}

	rec := fx.doDelete(t, apiPathSites+"/blog",
		map[string]any{"confirm": "blog", "expected_version": 1}, `"site:blog:1"`, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "nginx_test_failed" {
		t.Fatalf("envelope = %+v", env)
	}
	if n := fx.siteCount(t, "blog"); n != 1 {
		t.Fatalf("site rows after a refused archive = %d, want 1", n)
	}
	if n := fx.trashCount(t, "blog"); n != 0 {
		t.Fatalf("trash rows after a refused archive = %d, want 0", n)
	}
	after, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("the configuration was not put back: %v", err)
	}
	if string(after) != string(before) {
		t.Fatal("the configuration put back is not the one that was serving")
	}
}

// TestAPISiteDeletePreconditions walks §4.7 and §7.2 in the order the handler
// checks them: a body without confirm is 422 before the database is touched, a
// missing If-Match is 428 and a stale version is 409. None of them removes a
// row or writes a trash entry.
func TestAPISiteDeletePreconditions(t *testing.T) {
	cases := []struct {
		name    string
		body    map[string]any
		ifMatch string
		status  int
		code    string
		reason  string
	}{
		{"missing confirm", map[string]any{"expected_version": 1}, `"site:blog:1"`,
			http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_required"},
		{"wrong confirm", map[string]any{"confirm": "shop"}, `"site:blog:1"`,
			http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_mismatch"},
		{"no precondition", map[string]any{"confirm": "blog"}, "",
			http.StatusPreconditionRequired, codePreconditionRequired, ""},
		{"stale version", map[string]any{"confirm": "blog"}, `"site:blog:9"`,
			http.StatusConflict, codeVersionConflict, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newSiteDeleteFixture(t)
			fx.createBlog(t)
			rec := fx.doDelete(t, apiPathSites+"/blog", tc.body, tc.ifMatch, "")
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			env := envelopeOf(t, rec)
			if env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("envelope = %+v", env)
			}
			if got := env.Error.Details["reason"]; tc.reason != "" && got != tc.reason {
				t.Fatalf("details.reason = %v, want %q", got, tc.reason)
			}
			if n := fx.siteCount(t, "blog"); n != 1 {
				t.Fatalf("site rows after a refused delete = %d, want 1", n)
			}
			if n := fx.trashCount(t, "blog"); n != 0 {
				t.Fatalf("trash rows after a refused delete = %d, want 0", n)
			}
		})
	}
}

func TestAPISiteDeleteUnknownSite(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	rec := fx.doDelete(t, apiPathSites+"/nope",
		map[string]any{"confirm": "nope"}, `"site:nope:1"`, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "site_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

// TestAPISiteDeleteRemovesDatabaseBindings: a binding is a link to the site, so
// the delete retires it with the row in the same transaction. The other site's
// binding is not part of this delete.
func TestAPISiteDeleteRemovesDatabaseBindings(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	fx.seedSite(t, "shop")
	fx.bindDatabase(t, "blog", "app")
	fx.bindDatabase(t, "blog", "analytics")
	fx.bindDatabase(t, "shop", "app")

	fx.archiveBlog(t)

	if n := fx.bindingCount(t, "blog"); n != 0 {
		t.Fatalf("bindings of the deleted site = %d, want 0", n)
	}
	if n := fx.bindingCount(t, "shop"); n != 1 {
		t.Fatalf("bindings of the other site = %d, want 1", n)
	}
	if n := fx.siteCount(t, "shop"); n != 1 {
		t.Fatalf("the other site's row = %d, want 1", n)
	}
}

// TestAPISiteDeleteKeepsBindingsWhenTheRowDeleteFails: the binding cleanup is
// part of the row transaction, so a store that refuses it fails the whole
// delete. The handler then puts the file and the trash entry back: the site
// still serves and still has its links — no half-deleted site.
func TestAPISiteDeleteKeepsBindingsWhenTheRowDeleteFails(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	fx.bindDatabase(t, "blog", "app")
	if _, err := fx.db.SQL().Exec(`CREATE TRIGGER refuse_site_database_delete
			BEFORE DELETE ON sp_site_databases
		BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`); err != nil {
		t.Fatalf("install trigger: %v", err)
	}

	rec := fx.doDelete(t, apiPathSites+"/blog",
		map[string]any{"confirm": "blog", "expected_version": 1}, `"site:blog:1"`, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "internal" {
		t.Fatalf("envelope = %+v", env)
	}
	if n := fx.siteCount(t, "blog"); n != 1 {
		t.Fatalf("site rows after a failed delete = %d, want 1", n)
	}
	if n := fx.bindingCount(t, "blog"); n != 1 {
		t.Fatalf("bindings after a failed delete = %d, want 1", n)
	}
	if n := fx.trashCount(t, "blog"); n != 0 {
		t.Fatalf("trash rows after a failed delete = %d, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); err != nil {
		t.Fatalf("the configuration was not put back: %v", err)
	}
}
