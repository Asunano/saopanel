package agentcore

// P3b-3 tests for POST /v1/sites. The fixture is a real agent database plus a
// real SiteManager whose nginx is /bin/true: the six-step core is exercised end
// to end (row, pending version, apply, commit), and no test touches the host's
// nginx. The apply-failure test replaces the manager's run function, which is
// the same seam site_test.go uses.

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
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

type siteCreateFixture struct {
	s      *APIServer
	db     *store.DB
	mgr    *SiteManager
	conf   string // state/site-conf
	web    string // www
	apiTok string
}

func newSiteCreateFixture(t *testing.T) *siteCreateFixture {
	t.Helper()
	base := t.TempDir()
	db, err := store.OpenNode(context.Background(), filepath.Join(base, "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mgr := NewSiteManager(SiteOptions{
		NginxBin:    "/bin/true",
		ConfDir:     filepath.Join(base, "state", "site-conf"),
		IncludePath: filepath.Join(base, "etc", "nginx", "saopanel.conf"),
		WebRoot:     filepath.Join(base, "www"),
		LogDir:      filepath.Join(base, "logs"),
		AppsRoot:    filepath.Join(base, "apps"),
		CertDir:     filepath.Join(base, "state", "certs"),
		AcmeRoot:    filepath.Join(base, "state", "acme"),
		ServiceUser: "saopanel",
		WebUser:     "www-php",
	}, discardLogger())
	s, _ := newTestAPIServer(t, APIOptions{DB: db})
	s.agent.site = mgr
	return &siteCreateFixture{
		s: s, db: db, mgr: mgr,
		conf: mgr.opts.ConfDir, web: mgr.opts.WebRoot, apiTok: apiTestToken,
	}
}

// siteCreateBody is one valid static create; tests override single fields.
func siteCreateBody() map[string]any {
	return map[string]any{
		"id": "blog", "name": "Blog",
		"domains": []string{"blog.example.com"}, "runtime": "static",
	}
}

// post sends a create with the auth header. ifNoneMatch is the §7.2 guard; the
// tests that must be refused for a missing guard pass false, which is the only
// way to send no header at all.
func (fx *siteCreateFixture) post(t *testing.T, body any, ifNoneMatch bool, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, apiPathSites, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_create_01")
	if ifNoneMatch {
		req.Header.Set("If-None-Match", "*")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

func (fx *siteCreateFixture) seedSite(t *testing.T, id string) {
	t.Helper()
	if _, err := siterepo.New(fx.db.SQL(), "n_test", nil).CreateSite(context.Background(),
		siterepo.Site{ID: id, Name: id, Domains: []string{id + ".example.com"}}); err != nil {
		t.Fatalf("seed site %s: %v", id, err)
	}
}

func (fx *siteCreateFixture) siteCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_sites WHERE id = 'blog'`).Scan(&n); err != nil {
		t.Fatalf("count sites: %v", err)
	}
	return n
}

func TestAPISiteCreate(t *testing.T) {
	fx := newSiteCreateFixture(t)
	rec := fx.post(t, siteCreateBody(), true, "idem-site-create-1")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	out := dataAs[agentapi.Site](t, env)
	if out.ID != "blog" || out.Version != 1 || out.ConfigVersion != 1 {
		t.Fatalf("created site = %+v", out)
	}
	if out.ETag != `"site:blog:1"` || out.Root != filepath.Join(fx.web, "blog") {
		t.Fatalf("etag/root = %q/%q", out.ETag, out.Root)
	}
	if got := rec.Header().Get("Location"); got != apiPathSites+"/blog" {
		t.Fatalf("Location = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != out.ETag {
		t.Fatalf("ETag header = %q, body etag = %q", got, out.ETag)
	}

	var configVersion, resourceVersion int
	if err := fx.db.SQL().QueryRow(
		`SELECT version, resource_version FROM sp_sites WHERE id = 'blog'`).
		Scan(&configVersion, &resourceVersion); err != nil {
		t.Fatalf("site row: %v", err)
	}
	if configVersion != 1 || resourceVersion != 1 {
		t.Fatalf("site row versions = %d/%d, want 1/1", configVersion, resourceVersion)
	}

	var status, conf, sha, actor, tool string
	if err := fx.db.SQL().QueryRow(`SELECT status, conf, sha256, actor, tool
		FROM sp_site_versions WHERE site_id = 'blog' AND version = 1`).
		Scan(&status, &conf, &sha, &actor, &tool); err != nil {
		t.Fatalf("version row: %v", err)
	}
	if status != siterepo.StatusCurrent || actor != apiLocalAdminActor || tool != apiToolSitesCreate {
		t.Fatalf("version provenance = %q/%q/%q", status, actor, tool)
	}
	if sha != siterepo.ContentSHA256(conf) {
		t.Fatalf("sha = %q, want the digest of the rendered conf", sha)
	}
	onDisk, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf"))
	if err != nil {
		t.Fatalf("conf file: %v", err)
	}
	if string(onDisk) != conf {
		t.Fatalf("conf on disk differs from the version row")
	}
}

func TestAPISiteCreateIdempotentReplay(t *testing.T) {
	fx := newSiteCreateFixture(t)
	body := siteCreateBody()
	first := fx.post(t, body, true, "idem-site-create-replay")
	if first.Code != http.StatusCreated {
		t.Fatalf("first status = %d (%s)", first.Code, first.Body)
	}
	second := fx.post(t, body, true, "idem-site-create-replay")
	if second.Code != http.StatusCreated {
		t.Fatalf("replay status = %d (%s)", second.Code, second.Body)
	}
	if got := second.Header().Get(apiIdemReplayedHeader); got != "true" {
		t.Fatalf("%s = %q, want true", apiIdemReplayedHeader, got)
	}
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_versions WHERE site_id = 'blog'`).Scan(&n); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if n != 1 {
		t.Fatalf("versions after replay = %d, want 1", n)
	}
}

func TestAPISiteCreateRequiresIfNoneMatch(t *testing.T) {
	fx := newSiteCreateFixture(t)
	rec := fx.post(t, siteCreateBody(), false, "")
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("status = %d, want 428 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != codePreconditionRequired {
		t.Fatalf("envelope = %+v", env)
	}
	if n := fx.siteCount(t); n != 0 {
		t.Fatalf("site rows = %d after a refused create", n)
	}
}

func TestAPISiteCreateDuplicate(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	rec := fx.post(t, siteCreateBody(), true, "idem-site-create-dup")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeAlreadyExists {
		t.Fatalf("envelope = %+v", env)
	}
	if resource, _ := env.Error.Details["resource"].(string); resource != "site:blog" {
		t.Fatalf("details.resource = %v", env.Error.Details["resource"])
	}
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_versions WHERE site_id = 'blog'`).Scan(&n); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if n != 0 {
		t.Fatalf("versions for an existing site = %d, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("conf written for a refused create: %v", err)
	}
}

func TestAPISiteCreateRejectsBadBody(t *testing.T) {
	fx := newSiteCreateFixture(t)
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
		code string
	}{
		{"no domains", func(b map[string]any) { b["domains"] = []string{} }, "domain_required"},
		{"bad id", func(b map[string]any) { b["id"] = "Bad ID" }, "id_invalid"},
		{"unknown template version", func(b map[string]any) {
			b["template"], b["template_version"] = "static", 99
		}, "template_version_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := siteCreateBody()
			tc.edit(body)
			rec := fx.post(t, body, true, "")
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("code = %+v, want %q", env.Error, tc.code)
			}
		})
	}
	if n := fx.siteCount(t); n != 0 {
		t.Fatalf("site rows = %d after refused bodies", n)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("conf written for a refused body: %v", err)
	}
}

func TestAPISiteCreateApplyFailure(t *testing.T) {
	fx := newSiteCreateFixture(t)
	calls := 0
	fx.mgr.run = func(_ context.Context, _ string, _ []string, out io.Writer) error {
		calls++
		fmt.Fprint(out, "nginx: [emerg] test failed\n")
		if calls == 1 {
			return errors.New("exit status 1")
		}
		return nil
	}
	rec := fx.post(t, siteCreateBody(), true, "idem-site-create-apply")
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
	if n := fx.siteCount(t); n != 0 {
		t.Fatalf("site rows = %d after a refused apply, want 0", n)
	}
	var status string
	if err := fx.db.SQL().QueryRow(`SELECT status FROM sp_site_versions
		WHERE site_id = 'blog' AND version = 1`).Scan(&status); err != nil {
		t.Fatalf("version row: %v", err)
	}
	if status != siterepo.StatusFailed {
		t.Fatalf("version status = %q, want failed", status)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("conf survived a failed apply: %v", err)
	}
}

func TestAPISiteCreateUnavailable(t *testing.T) {
	body, err := json.Marshal(siteCreateBody())
	if err != nil {
		t.Fatal(err)
	}
	post := func(t *testing.T, s *APIServer) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, apiPathSites, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+apiTestToken)
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}
	assertUnavailable := func(t *testing.T, s *APIServer) {
		t.Helper()
		rec := post(t, s)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (%s)", rec.Code, rec.Body)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "sites_unavailable" {
			t.Fatalf("envelope = %+v", env)
		}
	}

	t.Run("no database", func(t *testing.T) {
		s, _ := newTestAPIServer(t, APIOptions{})
		assertUnavailable(t, s)
	})
	t.Run("no site manager", func(t *testing.T) {
		db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
		if err != nil {
			t.Fatalf("node db: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		s, _ := newTestAPIServer(t, APIOptions{DB: db})
		assertUnavailable(t, s)
	})
}
