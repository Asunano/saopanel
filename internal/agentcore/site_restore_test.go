package agentcore

// P3b-5 tests for POST /v1/sites/{id}/versions/{version}/restore. The fixture is
// P3b-3/P3b-4's: a real agent database plus a real SiteManager whose nginx is
// /bin/true, so a restore runs the whole six-step core against real files in a
// temp tree and never touches the host's nginx.
//
// Every test seeds its site through POST /v1/sites and produces version 2
// through PUT /v1/sites/{id}, because a restore needs a history to restore from
// and a current version that is not the target.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteRestoreFixture struct{ *siteUpdateFixture }

func newSiteRestoreFixture(t *testing.T) *siteRestoreFixture {
	t.Helper()
	return &siteRestoreFixture{siteUpdateFixture: newSiteUpdateFixture(t)}
}

// createVersion2 makes the second configuration version through a real update.
// The root is kept so the only difference is the rendered server_name, which
// gives the restore two distinct byte sequences to compare.
func (fx *siteRestoreFixture) createVersion2(t *testing.T) {
	t.Helper()
	body := fx.updateBody()
	body["root"] = filepath.Join(fx.web, "blog")
	rec := fx.put(t, "blog", body, `"site:blog:1"`, "idem-site-restore-seed-v2")
	if rec.Code != http.StatusOK {
		t.Fatalf("seed version 2 status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
}

func siteRestorePath(id string, version int) string {
	return fmt.Sprintf("%s/%s/versions/%d/restore", apiPathSites, id, version)
}

// postRestore sends one restore. A nil body sends no body at all, which is the
// If-Match-only form; ifMatch is optional for the 428 test.
func (fx *siteRestoreFixture) postRestore(t *testing.T, id string, version int, body any,
	ifMatch, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(jsonBytes(t, body))
	}
	req := httptest.NewRequest(http.MethodPost, siteRestorePath(id, version), r)
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_restore_01")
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

// TestAPISiteRestoreOldVersion is the whole contract of §3.4.3: restoring v1
// creates v3 with v1's bytes, v2 becomes superseded, v1 stays untouched, and
// the site row moves to config_version 3 / resource_version 3.
func TestAPISiteRestoreOldVersion(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	v1Conf := fx.confFile(t, "blog")
	fx.createVersion2(t)
	v2Conf := fx.confFile(t, "blog")
	if v2Conf == v1Conf {
		t.Fatal("the update did not change the rendered configuration")
	}

	rec := fx.postRestore(t, "blog", 1, nil, `"site:blog:2"`, "idem-site-restore-v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	out := dataAs[agentapi.Site](t, env)
	if out.ID != "blog" || out.Version != 3 || out.ConfigVersion != 3 {
		t.Fatalf("restored site = %+v, want version/config_version 3/3", out)
	}
	if out.ETag != `"site:blog:3"` || rec.Header().Get("ETag") != out.ETag {
		t.Fatalf("etag = %q header %q, want \"site:blog:3\"", out.ETag, rec.Header().Get("ETag"))
	}

	row := fx.siteRow(t, "blog")
	if row.version != 3 || row.rv != 3 {
		t.Fatalf("site row = %+v, want config_version 3 and resource_version 3", row)
	}
	versions := fx.versionRows(t, "blog")
	if len(versions) != 3 {
		t.Fatalf("version rows = %d, want 3", len(versions))
	}
	if versions[0].status != siterepo.StatusSuperseded {
		t.Fatalf("version 1 status = %q, want superseded (history is immutable)", versions[0].status)
	}
	if versions[1].status != siterepo.StatusSuperseded {
		t.Fatalf("version 2 status = %q, want superseded", versions[1].status)
	}
	restored := versions[2]
	if restored.version != 3 || restored.status != siterepo.StatusCurrent ||
		restored.base != 2 || restored.tool != apiToolSitesRestore ||
		restored.actor != apiLocalAdminActor {
		t.Fatalf("restored version row = %+v", restored)
	}
	if restored.conf != v1Conf {
		t.Fatalf("restored conf differs from the target version bytes")
	}
	if restored.sha != siterepo.ContentSHA256(v1Conf) {
		t.Fatalf("restored sha = %q, want the digest of the target conf", restored.sha)
	}
	if now := fx.confFile(t, "blog"); now != v1Conf {
		t.Fatalf("conf on disk is not the target version's bytes")
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions after a commit = %d, want 0", n)
	}
}

// TestAPISiteRestoreCurrentVersionStillCreatesNew pins the "target == current"
// case: a restore is a new version even when the bytes are already serving, so
// the history records the action and the ETag changes.
func TestAPISiteRestoreCurrentVersionStillCreatesNew(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	fx.createVersion2(t)
	v2Conf := fx.confFile(t, "blog")

	rec := fx.postRestore(t, "blog", 2, nil, `"site:blog:2"`, "idem-site-restore-current")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.Site](t, envelopeOf(t, rec))
	if out.Version != 3 || out.ConfigVersion != 3 {
		t.Fatalf("restored site = %+v, want a new version 3", out)
	}
	versions := fx.versionRows(t, "blog")
	if len(versions) != 3 {
		t.Fatalf("version rows = %d, want 3", len(versions))
	}
	if versions[1].status != siterepo.StatusSuperseded {
		t.Fatalf("the previous current status = %q, want superseded", versions[1].status)
	}
	if versions[2].status != siterepo.StatusCurrent || versions[2].base != 2 ||
		versions[2].conf != v2Conf {
		t.Fatalf("new current = %+v, want v2 bytes with base 2", versions[2])
	}
	if now := fx.confFile(t, "blog"); now != v2Conf {
		t.Fatalf("conf changed when restoring the current version")
	}
}

// TestAPISiteRestorePreconditions covers the §7.2/§7.3 matrix: no precondition
// is 428, a stale site ETag is 409 with the current validator, an unknown
// version is 404, and expected_version is the body alternative that works.
func TestAPISiteRestorePreconditions(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	v1Conf := fx.confFile(t, "blog")

	rec := fx.postRestore(t, "blog", 1, nil, "", "")
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing precondition status = %d, want 428 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != codePreconditionRequired {
		t.Fatalf("envelope = %+v", env)
	}
	if now := fx.confFile(t, "blog"); now != v1Conf {
		t.Fatalf("conf changed after a 428")
	}

	// A site that does not exist is 404, not 428: there is no version to name.
	rec = fx.postRestore(t, "nope", 1, nil, `"site:nope:1"`, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing site status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "site_not_found" {
		t.Fatalf("envelope = %+v", env)
	}

	fx.createVersion2(t)
	rec = fx.postRestore(t, "blog", 1, nil, `"site:blog:1"`, "idem-site-restore-stale")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale etag status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeVersionConflict {
		t.Fatalf("envelope = %+v", env)
	}
	if got, _ := env.Error.Details["current_etag"].(string); got != `"site:blog:2"` {
		t.Fatalf("details.current_etag = %v", env.Error.Details["current_etag"])
	}
	if got, _ := env.Error.Details["current_version"].(float64); got != 2 {
		t.Fatalf("details.current_version = %v", env.Error.Details["current_version"])
	}

	rec = fx.postRestore(t, "blog", 99, nil, `"site:blog:2"`, "idem-site-restore-missing")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown version status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "version_not_found" {
		t.Fatalf("envelope = %+v", env)
	}

	// expected_version is §7.2's body alternative to If-Match.
	rec = fx.postRestore(t, "blog", 1, map[string]any{"expected_version": 2}, "", "idem-site-restore-ev")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected_version status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if out := dataAs[agentapi.Site](t, envelopeOf(t, rec)); out.Version != 3 {
		t.Fatalf("restored site = %+v, want version 3", out)
	}
}

// TestAPISiteRestoreApplyFailure pins the refused-configuration path: the new
// version is failed, the site row and the serving file are exactly what they
// were, and the 422 carries nginx's output.
func TestAPISiteRestoreApplyFailure(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	fx.createVersion2(t)
	oldConf := fx.confFile(t, "blog")

	calls := 0
	fx.mgr.run = func(_ context.Context, _ string, _ []string, out io.Writer) error {
		calls++
		fmt.Fprint(out, "nginx: [emerg] test failed\n")
		if calls == 1 {
			return errors.New("exit status 1")
		}
		return nil
	}
	rec := fx.postRestore(t, "blog", 1, nil, `"site:blog:2"`, "idem-site-restore-apply")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "nginx_test_failed" {
		t.Fatalf("envelope = %+v", env)
	}
	if output, _ := env.Error.Details["output"].(string); output == "" {
		t.Fatalf("details.output = %v, want the nginx output", env.Error.Details["output"])
	}
	if restored, _ := env.Error.Details["restored"].(bool); !restored {
		t.Fatalf("details.restored = %v, want true", env.Error.Details["restored"])
	}

	versions := fx.versionRows(t, "blog")
	if len(versions) != 3 {
		t.Fatalf("version rows = %d, want the failed attempt recorded", len(versions))
	}
	if versions[2].status != siterepo.StatusFailed || versions[2].base != 2 ||
		versions[2].tool != apiToolSitesRestore {
		t.Fatalf("failed version = %+v", versions[2])
	}
	if row := fx.siteRow(t, "blog"); row.version != 2 || row.rv != 2 {
		t.Fatalf("site row after a refused restore = %+v, want 2/2", row)
	}
	if now := fx.confFile(t, "blog"); now != oldConf {
		t.Fatalf("conf was not restored after a refused apply")
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions after a failed apply = %d, want 0", n)
	}
}

// TestAPISiteRestoreRefusesPendingVersion pins the §3.3 precheck: a pending row
// from an interrupted change is 409 site_busy with the restore_pending reason,
// not a second in-flight version.
func TestAPISiteRestoreRefusesPendingVersion(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	v1Conf := fx.confFile(t, "blog")

	repo := siterepo.New(fx.db.SQL(), "n_test", nil)
	if _, err := repo.CreatePending(context.Background(), siterepo.Version{
		SiteID: "blog", Conf: "server { listen 80; }\n", BaseVersion: 1,
		Tool: apiToolSitesUpdate,
	}); err != nil {
		t.Fatalf("seed pending version: %v", err)
	}

	rec := fx.postRestore(t, "blog", 1, nil, `"site:blog:1"`, "idem-site-restore-pending")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "site_busy" {
		t.Fatalf("envelope = %+v", env)
	}
	if got, _ := env.Error.Details["reason"].(string); got != "restore_pending" {
		t.Fatalf("details.reason = %v, want restore_pending", env.Error.Details["reason"])
	}
	if got, _ := env.Error.Details["pending_version"].(float64); got != 2 {
		t.Fatalf("details.pending_version = %v, want 2", env.Error.Details["pending_version"])
	}
	if row := fx.siteRow(t, "blog"); row.version != 1 || row.rv != 1 {
		t.Fatalf("site row moved after a pending refusal: %+v", row)
	}
	if now := fx.confFile(t, "blog"); now != v1Conf {
		t.Fatalf("conf changed after a pending refusal")
	}
}

// TestAPISiteRestoreMethodNotAllowed pins the route's only method. The restore
// path is not a version read, so a GET is 405 rather than falling through to
// the three-segment handler.
func TestAPISiteRestoreMethodNotAllowed(t *testing.T) {
	fx := newSiteRestoreFixture(t)
	fx.createBlog(t)
	path := siteRestorePath("blog", 1)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := apiDo(t, fx.s, method, path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405 (%s)", method, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != http.MethodPost {
			t.Fatalf("%s Allow = %q, want POST", method, got)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s envelope = %+v", method, env)
		}
	}
}
