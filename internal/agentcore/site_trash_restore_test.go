package agentcore

// P3b-6 tests for POST /v1/sites/trash/{trash_id}/restore. The fixture is
// P3b-6's delete fixture: every entry under test is produced by a real
// DELETE /v1/sites/{id}, so the restore re-creates the row and the bytes the
// delete actually archived, and the two endpoints are tested against each
// other rather than against a hand-built row.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteTrashRestoreFixture struct{ *siteDeleteFixture }

func newSiteTrashRestoreFixture(t *testing.T) *siteTrashRestoreFixture {
	t.Helper()
	return &siteTrashRestoreFixture{siteDeleteFixture: newSiteDeleteFixture(t)}
}

// siteTrashRestoreAnswer is the wire shape the handler promises: a flattened
// Site plus the trash handle.
type siteTrashRestoreAnswer struct {
	agentapi.Site
	TrashID string `json:"trash_id"`
}

// postRestore sends one restore. body nil sends no body at all; the optional
// expected_version is not part of this route's contract and is ignored.
func (fx *siteTrashRestoreFixture) postRestore(t *testing.T, trashID string,
	body any, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(jsonBytes(t, body))
	}
	req := httptest.NewRequest(http.MethodPost,
		apiPathSitesTrash+"/"+trashID+"/restore", r)
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_trash_restore_01")
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// trashRestoredAt reads the lifecycle stamp straight from the row; nil means
// the entry is still unrestored.
func (fx *siteTrashRestoreFixture) trashRestoredAt(t *testing.T, trashID string) any {
	t.Helper()
	var at any
	if err := fx.db.SQL().QueryRow(
		`SELECT restored_at FROM sp_site_trash WHERE id = ?`, trashID).Scan(&at); err != nil {
		t.Fatalf("read trash restored_at: %v", err)
	}
	return at
}

// TestAPISiteTrashRestoreRecreatesTheSite is the whole contract: the row comes
// back with the next config/resource versions, the archived bytes become the
// current version, the entry is stamped restored and its file is purged.
func TestAPISiteTrashRestoreRecreatesTheSite(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	confBefore := fx.confFile(t, "blog")
	deleted := fx.archiveBlog(t)

	rec := fx.postRestore(t, deleted.TrashID, nil, "idem-site-trash-restore-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	out := dataAs[siteTrashRestoreAnswer](t, env)
	if out.ID != "blog" || out.Version != 2 || out.ConfigVersion != 2 {
		t.Fatalf("restored site = %+v, want version/config_version 2/2", out)
	}
	if out.TrashID != deleted.TrashID {
		t.Fatalf("trash_id = %q, want %q", out.TrashID, deleted.TrashID)
	}
	if out.ETag != `"site:blog:2"` || rec.Header().Get("ETag") != out.ETag {
		t.Fatalf("etag = %q header %q, want \"site:blog:2\"", out.ETag, rec.Header().Get("ETag"))
	}
	assertRestoredSiteRows(t, fx, confBefore)
	if now := fx.confFile(t, "blog"); now != confBefore {
		t.Fatal("conf on disk is not the archived configuration")
	}
	if files := fx.trashFiles(t, "blog"); len(files) != 0 {
		t.Fatalf("trashed files after a successful restore = %v, want none", files)
	}
	if n := fx.trashCount(t, "blog"); n != 1 {
		t.Fatalf("trash rows after restore = %d, want the restored record kept", n)
	}
	if at := fx.trashRestoredAt(t, deleted.TrashID); at == nil {
		t.Fatal("trash entry is not stamped restored")
	}
}

// assertRestoredSiteRows checks the two database halves: the row's counters
// and the version the restore wrote from the archived bytes.
func assertRestoredSiteRows(t *testing.T, fx *siteTrashRestoreFixture, confBefore string) {
	t.Helper()
	row := fx.siteRow(t, "blog")
	if row.version != 2 || row.rv != 2 {
		t.Fatalf("site row = %+v, want config_version 2 and resource_version 2", row)
	}
	if row.name != "Blog" || row.root != filepath.Join(fx.web, "blog") {
		t.Fatalf("restored row lost the snapshot: %+v", row)
	}

	versions := fx.versionRows(t, "blog")
	if len(versions) != 2 {
		t.Fatalf("version rows = %d, want 2", len(versions))
	}
	if versions[0].status != siterepo.StatusSuperseded {
		t.Fatalf("version 1 status = %q, want superseded", versions[0].status)
	}
	restored := versions[1]
	if restored.version != 2 || restored.status != siterepo.StatusCurrent {
		t.Fatalf("restored version = %+v, want current v2", restored)
	}
	if restored.base != 1 || restored.tool != apiToolSitesRestore ||
		restored.actor != apiLocalAdminActor {
		t.Fatalf("restored provenance = %+v", restored)
	}
	if restored.conf != confBefore {
		t.Fatal("restored conf is not the configuration that was deleted")
	}
}

func TestAPISiteTrashRestoreUnknownEntry(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	rec := fx.postRestore(t, "trash_missing", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "trash_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

// TestAPISiteTrashRestoreTwiceIsConflict proves the entry is one-shot: the
// second caller is told it was already restored, not given a second site.
func TestAPISiteTrashRestoreTwiceIsConflict(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	deleted := fx.archiveBlog(t)
	if rec := fx.postRestore(t, deleted.TrashID, nil, "idem-site-trash-restore-2"); rec.Code != http.StatusOK {
		t.Fatalf("first restore status = %d (%s)", rec.Code, rec.Body)
	}

	rec := fx.postRestore(t, deleted.TrashID, nil, "idem-site-trash-restore-3")
	if rec.Code != http.StatusConflict {
		t.Fatalf("second restore status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "trash_conflict" {
		t.Fatalf("envelope = %+v", env)
	}
	if got := env.Error.Details["reason"]; got != "restored" {
		t.Fatalf("details.reason = %v, want restored", got)
	}
	if n := fx.siteCount(t, "blog"); n != 1 {
		t.Fatalf("site rows after a refused second restore = %d, want 1", n)
	}
}

// TestAPISiteTrashRestoreExpiredEntry pins the 410: the retention window is
// measured from the deletion, and an entry past it can only be purged.
func TestAPISiteTrashRestoreExpiredEntry(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	deleted := fx.archiveBlog(t)
	if _, err := fx.db.SQL().Exec(
		`UPDATE sp_site_trash SET expires_at = ? WHERE id = ?`,
		apiTestNow.Add(-time.Hour).UnixMilli(), deleted.TrashID); err != nil {
		t.Fatalf("expire trash: %v", err)
	}

	rec := fx.postRestore(t, deleted.TrashID, nil, "")
	if rec.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "trash_expired" {
		t.Fatalf("envelope = %+v", env)
	}
	if n := fx.siteCount(t, "blog"); n != 0 {
		t.Fatalf("site rows after an expired restore = %d, want 0", n)
	}
	if at := fx.trashRestoredAt(t, deleted.TrashID); at != nil {
		t.Fatal("an expired entry must not be stamped restored")
	}
}

// TestAPISiteTrashRestoreExistingSite: the id was re-created after the delete.
// The restore refuses instead of overwriting a site that is serving now.
func TestAPISiteTrashRestoreExistingSite(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	deleted := fx.archiveBlog(t)
	if _, err := siterepo.New(fx.db.SQL(), "n_test", nil).CreateSite(
		context.Background(), siterepo.Site{
			ID: "blog", Name: "Blog again", Domains: []string{"blog.example.com"},
		}); err != nil {
		t.Fatalf("seed the re-created site: %v", err)
	}

	rec := fx.postRestore(t, deleted.TrashID, nil, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeAlreadyExists {
		t.Fatalf("envelope = %+v", env)
	}
	if row := fx.siteRow(t, "blog"); row.name != "Blog again" || row.version != 1 {
		t.Fatalf("the existing site was changed: %+v", row)
	}
	if at := fx.trashRestoredAt(t, deleted.TrashID); at != nil {
		t.Fatal("a refused restore must not stamp the entry restored")
	}
}

// TestAPISiteTrashRestoreApplyFailure: nginx refuses the archived
// configuration. The pending version becomes failed, the site row is removed
// again, and the trash entry stays exactly as recoverable as it was.
func TestAPISiteTrashRestoreApplyFailure(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	deleted := fx.archiveBlog(t)
	// The first -t (with the restored file) fails; the second one, after Apply
	// removed it again, passes. That is the host that refuses this
	// configuration but is healthy without it.
	calls := 0
	fx.mgr.run = func(_ context.Context, _ string, _ []string, out io.Writer) error {
		calls++
		if calls == 1 {
			return errors.New("nginx: [emerg] unknown directive in the restored configuration")
		}
		return nil
	}

	rec := fx.postRestore(t, deleted.TrashID, nil, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil {
		t.Fatalf("envelope = %+v", env)
	}
	if env.Error.Code != "nginx_test_failed" {
		t.Fatalf("error code = %q message %q, want nginx_test_failed",
			env.Error.Code, env.Error.Message)
	}
	if n := fx.siteCount(t, "blog"); n != 0 {
		t.Fatalf("site rows after a refused apply = %d, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("a refused apply left its configuration file: %v", err)
	}
	versions := fx.versionRows(t, "blog")
	if len(versions) != 2 || versions[1].status != siterepo.StatusFailed {
		t.Fatalf("version rows = %+v, want the restore attempt kept as failed", versions)
	}
	if n := fx.trashCount(t, "blog"); n != 1 {
		t.Fatalf("trash rows after a refused apply = %d, want 1", n)
	}
	if at := fx.trashRestoredAt(t, deleted.TrashID); at != nil {
		t.Fatal("a refused apply must not stamp the entry restored")
	}
	if files := fx.trashFiles(t, "blog"); len(files) != 1 {
		t.Fatalf("trashed files after a refused apply = %v, want the archive kept", files)
	}
}

// TestAPISiteTrashRestoreRouteIsNotThePurge: the action path owns only POST.
// A DELETE there is a 405 naming POST, not a purge of an entry named
// "restore".
func TestAPISiteTrashRestoreRouteIsNotThePurge(t *testing.T) {
	fx := newSiteTrashRestoreFixture(t)
	fx.createBlog(t)
	deleted := fx.archiveBlog(t)

	req := httptest.NewRequest(http.MethodDelete,
		apiPathSitesTrash+"/"+deleted.TrashID+"/restore", nil)
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodPost {
		t.Fatalf("Allow = %q, want POST", got)
	}
	if n := fx.trashCount(t, "blog"); n != 1 {
		t.Fatalf("trash rows after a refused method = %d, want 1", n)
	}
}
