package agentcore

// P3b-4 tests for PUT /v1/sites/{id}. The fixture is P3b-3's: a real agent
// database plus a real SiteManager whose nginx is /bin/true, so the six-step
// core runs end to end and no test touches the host's nginx. Every test seeds
// its site through POST /v1/sites, because an update starts from a row, a
// current version and a file a real create wrote.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteUpdateFixture struct{ *siteCreateFixture }

func newSiteUpdateFixture(t *testing.T) *siteUpdateFixture {
	t.Helper()
	return &siteUpdateFixture{siteCreateFixture: newSiteCreateFixture(t)}
}

func (fx *siteUpdateFixture) createBlog(t *testing.T) {
	t.Helper()
	rec := fx.post(t, siteCreateBody(), true, "idem-site-update-seed")
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed create status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
}

// updateBody changes what the create wrote — name, domains and root — so a
// handler that only bumped the counters fails the assertions.
func (fx *siteUpdateFixture) updateBody() map[string]any {
	return map[string]any{
		"name":    "Blog Two",
		"domains": []string{"www.blog.example.com", "blog.example.com"},
		"root":    filepath.Join(fx.web, "blog-v2"),
		"runtime": "static",
	}
}

func (fx *siteUpdateFixture) put(t *testing.T, id string, body any,
	ifMatch, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, apiPathSites+"/"+id, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_update_01")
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

// confFile is the rendered configuration on disk for one site.
func (fx *siteUpdateFixture) confFile(t *testing.T, id string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.conf, id+".conf"))
	if err != nil {
		t.Fatalf("conf file for %s: %v", id, err)
	}
	return string(raw)
}

// siteRowState is the mutable part of sp_sites, read in column order.
type siteRowState struct {
	name    string
	domains string
	root    string
	version int
	rv      int
}

func (fx *siteUpdateFixture) siteRow(t *testing.T, id string) siteRowState {
	t.Helper()
	var s siteRowState
	if err := fx.db.SQL().QueryRow(
		`SELECT name, domains, root, version, resource_version
		   FROM sp_sites WHERE id = ?`, id).
		Scan(&s.name, &s.domains, &s.root, &s.version, &s.rv); err != nil {
		t.Fatalf("site row %s: %v", id, err)
	}
	return s
}

// versionRow is one sp_site_versions row without its note.
type versionRow struct {
	version      int
	status, conf string
	sha          string
	base         int
	actor, tool  string
}

func (fx *siteUpdateFixture) versionRows(t *testing.T, id string) []versionRow {
	t.Helper()
	rows, err := fx.db.SQL().Query(
		`SELECT version, status, conf, sha256, base_version, actor, tool
		   FROM sp_site_versions WHERE site_id = ? ORDER BY version`, id)
	if err != nil {
		t.Fatalf("version rows %s: %v", id, err)
	}
	defer rows.Close()
	var out []versionRow
	for rows.Next() {
		var v versionRow
		if err := rows.Scan(&v.version, &v.status, &v.conf, &v.sha, &v.base,
			&v.actor, &v.tool); err != nil {
			t.Fatalf("scan version row: %v", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("version rows: %v", err)
	}
	return out
}

func (fx *siteUpdateFixture) pendingCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(`SELECT COUNT(*) FROM sp_site_versions
		WHERE site_id = ? AND status = ?`, id, siterepo.StatusPending).Scan(&n); err != nil {
		t.Fatalf("count pending versions: %v", err)
	}
	return n
}

// assertNoSiteChange proves a refused request left the row, the history and the
// file exactly as the caller read them.
func (fx *siteUpdateFixture) assertNoSiteChange(t *testing.T, oldConf string, versions int) {
	t.Helper()
	if row := fx.siteRow(t, "blog"); row.version != 1 || row.rv != 1 ||
		row.name != "Blog" || row.root != filepath.Join(fx.web, "blog") {
		t.Fatalf("site row moved after a refused update: %+v", row)
	}
	if n := len(fx.versionRows(t, "blog")); n != versions {
		t.Fatalf("version rows = %d after a refused update, want %d", n, versions)
	}
	if now := fx.confFile(t, "blog"); now != oldConf {
		t.Fatalf("conf changed after a refused update")
	}
}

func TestAPISiteUpdate(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
	oldRoot := filepath.Join(fx.web, "blog")
	oldConf := fx.confFile(t, "blog")

	rec := fx.put(t, "blog", fx.updateBody(), `"site:blog:1"`, "idem-site-update-1")
	fx.assertUpdateResponse(t, rec)
	fx.assertCommittedUpdate(t, oldConf)
	// The root moved and the old tree is kept: an update never deletes what the
	// site used to serve.
	if _, err := os.Stat(oldRoot); err != nil {
		t.Fatalf("old root after an update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.web, "blog-v2")); err != nil {
		t.Fatalf("new root after an update: %v", err)
	}
}

// assertUpdateResponse checks the envelope, ETag and metadata of a 200.
func (fx *siteUpdateFixture) assertUpdateResponse(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	out := dataAs[agentapi.Site](t, env)
	if out.ID != "blog" || out.Version != 2 || out.ConfigVersion != 2 {
		t.Fatalf("updated site = %+v, want version/config_version 2/2", out)
	}
	if out.ETag != `"site:blog:2"` {
		t.Fatalf("etag = %q, want \"site:blog:2\"", out.ETag)
	}
	if got := rec.Header().Get("ETag"); got != out.ETag {
		t.Fatalf("ETag header = %q, body etag = %q", got, out.ETag)
	}
	if out.Name != "Blog Two" || len(out.Domains) != 2 ||
		out.Root != filepath.Join(fx.web, "blog-v2") {
		t.Fatalf("updated metadata = %+v", out)
	}
}

// assertCommittedUpdate checks the row, the history and the file after a 200.
func (fx *siteUpdateFixture) assertCommittedUpdate(t *testing.T, oldConf string) {
	t.Helper()
	row := fx.siteRow(t, "blog")
	if row.version != 2 || row.rv != 2 || row.name != "Blog Two" ||
		row.root != filepath.Join(fx.web, "blog-v2") ||
		row.domains != `["www.blog.example.com","blog.example.com"]` {
		t.Fatalf("stored row = %+v", row)
	}
	versions := fx.versionRows(t, "blog")
	if len(versions) != 2 {
		t.Fatalf("version rows = %d, want 2", len(versions))
	}
	if versions[0].status != siterepo.StatusSuperseded {
		t.Fatalf("version 1 status = %q, want superseded", versions[0].status)
	}
	live := versions[1]
	if live.status != siterepo.StatusCurrent || live.base != 1 ||
		live.tool != apiToolSitesUpdate || live.actor != apiLocalAdminActor {
		t.Fatalf("version 2 row = %+v", live)
	}
	if live.sha != siterepo.ContentSHA256(live.conf) {
		t.Fatalf("version 2 sha = %q, want the digest of its conf", live.sha)
	}
	onDisk := fx.confFile(t, "blog")
	if onDisk != live.conf {
		t.Fatalf("conf on disk differs from the current version row")
	}
	if onDisk == oldConf {
		t.Fatalf("conf on disk was not replaced by the update")
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions after a commit = %d, want 0", n)
	}
}

func TestAPISiteUpdateRequiresPrecondition(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
	oldConf := fx.confFile(t, "blog")

	rec := fx.put(t, "blog", fx.updateBody(), "", "idem-site-update-428")
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("status = %d, want 428 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != codePreconditionRequired {
		t.Fatalf("envelope = %+v", env)
	}
	fx.assertNoSiteChange(t, oldConf, 1)

	// A site that does not exist is 404, not 428: there is no version to name.
	if rec := fx.put(t, "nope", fx.updateBody(), `"site:nope:1"`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing site status = %d, want 404 (%s)", rec.Code, rec.Body)
	}

	// expected_version is §7.2's body alternative to If-Match.
	body := fx.updateBody()
	body["expected_version"] = 1
	if rec := fx.put(t, "blog", body, "", "idem-site-update-ev"); rec.Code != http.StatusOK {
		t.Fatalf("expected_version status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
}

func TestAPISiteUpdateStaleETag(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
	first := fx.put(t, "blog", fx.updateBody(), `"site:blog:1"`, "idem-site-update-first")
	if first.Code != http.StatusOK {
		t.Fatalf("first update status = %d (%s)", first.Code, first.Body)
	}
	confAfterFirst := fx.confFile(t, "blog")

	body := fx.updateBody()
	body["name"] = "Blog Three"
	rec := fx.put(t, "blog", body, `"site:blog:1"`, "idem-site-update-stale")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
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
	if got, _ := env.Error.Details["expected_version"].(float64); got != 1 {
		t.Fatalf("details.expected_version = %v", env.Error.Details["expected_version"])
	}
	if row := fx.siteRow(t, "blog"); row.version != 2 || row.rv != 2 || row.name != "Blog Two" {
		t.Fatalf("row moved after a stale update: %+v", row)
	}
	if n := len(fx.versionRows(t, "blog")); n != 2 {
		t.Fatalf("version rows = %d after a 409, want 2", n)
	}
	if now := fx.confFile(t, "blog"); now != confAfterFirst {
		t.Fatalf("conf changed after a 409")
	}
}

func TestAPISiteUpdateBodyIDMismatch(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
	oldConf := fx.confFile(t, "blog")

	body := fx.updateBody()
	body["id"] = "other"
	rec := fx.put(t, "blog", body, `"site:blog:1"`, "idem-site-update-idm")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "id_mismatch" {
		t.Fatalf("envelope = %+v", env)
	}
	if got, _ := env.Error.Details["path_id"].(string); got != "blog" {
		t.Fatalf("details.path_id = %v", env.Error.Details["path_id"])
	}
	if got, _ := env.Error.Details["body_id"].(string); got != "other" {
		t.Fatalf("details.body_id = %v", env.Error.Details["body_id"])
	}
	fx.assertNoSiteChange(t, oldConf, 1)
}

func TestAPISiteUpdateRenderFailure(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
	oldConf := fx.confFile(t, "blog")

	body := fx.updateBody()
	body["template"], body["template_version"] = "static", 99
	rec := fx.put(t, "blog", body, `"site:blog:1"`, "idem-site-update-render")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "template_version_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
	fx.assertNoSiteChange(t, oldConf, 1)
}

func TestAPISiteUpdateApplyFailure(t *testing.T) {
	fx := newSiteUpdateFixture(t)
	fx.createBlog(t)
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
	body := fx.updateBody()
	body["root"] = filepath.Join(fx.web, "blog")
	rec := fx.put(t, "blog", body, `"site:blog:1"`, "idem-site-update-apply")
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
	// The row is exactly the one the caller read: a refused configuration must
	// not move the version the retry will name.
	versions := fx.versionRows(t, "blog")
	if len(versions) != 2 {
		t.Fatalf("version rows = %d, want the failed attempt recorded", len(versions))
	}
	if row := fx.siteRow(t, "blog"); row.version != 1 || row.rv != 1 || row.name != "Blog" {
		t.Fatalf("site row after a refused apply = %+v", row)
	}
	if versions[1].status != siterepo.StatusFailed || versions[1].base != 1 {
		t.Fatalf("failed version = %+v", versions[1])
	}
	if now := fx.confFile(t, "blog"); now != oldConf {
		t.Fatalf("conf was not restored after a refused apply")
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions after a failed apply = %d, want 0", n)
	}
}
