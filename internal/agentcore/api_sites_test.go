package agentcore

// P3a tests for the read-only site surface (GET /v1/sites, GET /v1/sites/{id}).
// The fixture writes real rows into a real agent database with plain SQL: the
// endpoints are readers, so those rows are their only input. The site store is
// the node DB, never the panel DB, so nothing here touches internal/site.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

// siteTestCreated is the oldest fixture stamp; each row is an offset from it.
var siteTestCreated = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// siteFixture is a server whose only wired input is a real agent database.
type siteFixture struct {
	s  *APIServer
	db *store.DB
}

func newSiteFixture(t *testing.T) *siteFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, _ := newTestAPIServer(t, APIOptions{DB: db})
	fx := &siteFixture{s: s, db: db}
	fx.seed(t)
	return fx
}

// seed inserts beta first and alpha second so a list that accidentally keeps
// insertion order cannot pass; gamma carries a domains value that is not JSON,
// which is the read relaxation under test.
func (fx *siteFixture) seed(t *testing.T) {
	t.Helper()
	fx.insert(t, agentapi.Site{
		ID: "beta", Name: "Beta Shop", Domains: []string{},
		Root: "/opt/saopanel/www/beta", Runtime: "static", Listen: 80,
		ConfigVersion: 1, Version: 2,
		Template: "static", TemplateVersion: 1,
		Category:  "默认分类",
		CreatedAt: siteTestCreated, UpdatedAt: siteTestCreated.Add(time.Hour),
	})
	fx.insert(t, agentapi.Site{
		ID: "alpha", Name: "Alpha Blog",
		Domains: []string{"a.example.com", "www.a.example.com"},
		Root:    "/opt/saopanel/www/alpha", Runtime: "php", Listen: 80,
		ConfigVersion: 3, Version: 7,
		Template: "php", TemplateVersion: 2,
		TLS: true, ForceHTTPS: true, HSTS: false,
		PHPVersion: "8.3", Upstream: "", Category: "默认分类",
		CreatedAt: siteTestCreated.Add(2 * time.Hour),
		UpdatedAt: siteTestCreated.Add(3 * time.Hour),
	})
	fx.insertRaw(t, agentapi.Site{
		ID: "gamma", Name: "Gamma Broken", Root: "/opt/saopanel/www/gamma",
		Runtime: "static", ConfigVersion: 1, Version: 1,
		Template: "static", TemplateVersion: 1,
		CreatedAt: siteTestCreated.Add(4 * time.Hour),
		UpdatedAt: siteTestCreated.Add(4 * time.Hour),
	}, `not-json`)
}

const siteInsertSQL = `INSERT INTO sp_sites
	(id, name, domains, root, runtime, listen_port, version, resource_version,
	 template, template_version, tls, force_https, hsts, php_version, upstream,
	 category, created_at, updated_at)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// insert stores one fixture row, encoding Domains as its JSON form.
func (fx *siteFixture) insert(t *testing.T, v agentapi.Site) {
	t.Helper()
	raw, err := json.Marshal(v.Domains)
	if err != nil {
		t.Fatalf("marshal domains for %s: %v", v.ID, err)
	}
	fx.insertRaw(t, v, string(raw))
}

// insertRaw stores one fixture row with an explicit domains column value.
func (fx *siteFixture) insertRaw(t *testing.T, v agentapi.Site, domains string) {
	t.Helper()
	_, err := fx.db.SQL().ExecContext(context.Background(), siteInsertSQL,
		v.ID, v.Name, domains, v.Root, v.Runtime, v.Listen,
		v.ConfigVersion, v.Version, v.Template, v.TemplateVersion,
		boolAsInt(v.TLS), boolAsInt(v.ForceHTTPS), boolAsInt(v.HSTS),
		v.PHPVersion, v.Upstream, v.Category,
		v.CreatedAt.UnixMilli(), v.UpdatedAt.UnixMilli())
	if err != nil {
		t.Fatalf("insert site %s: %v", v.ID, err)
	}
}

func boolAsInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestAPISitesList pins order, the version mapping and the etag rule: the row's
// version column is config_version, resource_version is version, and the etag
// number is the resource version.
func TestAPISitesList(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites, apiTestToken, "req_client_0002")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.SiteList](t, envelopeOf(t, rec))
	if list.HasMore {
		t.Fatal("has_more = true, P3a returns the whole list")
	}
	// The fixture server has no SiteManager, so the list falls back to the
	// process layout: the same two paths NewSiteManager would default to.
	if list.WebRoot != paths.WWW() || list.ConfDir != paths.SiteConf() {
		t.Errorf("layout = %q / %q, want %q / %q",
			list.WebRoot, list.ConfDir, paths.WWW(), paths.SiteConf())
	}
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	if want := []string{"alpha", "beta", "gamma"}; !equalStrings(ids, want) {
		t.Fatalf("ids = %v, want %v (sorted by id)", ids, want)
	}

	alpha := list.Items[0]
	if alpha.Name != "Alpha Blog" || alpha.Runtime != "php" || alpha.Listen != 80 {
		t.Errorf("alpha = %+v", alpha)
	}
	if want := []string{"a.example.com", "www.a.example.com"}; !equalStrings(alpha.Domains, want) {
		t.Errorf("alpha domains = %v, want %v", alpha.Domains, want)
	}
	// The two numbers are the whole point of the mapping: version is the
	// resource_version column, config_version the version column.
	if alpha.ConfigVersion != 3 || alpha.Version != 7 {
		t.Errorf("alpha versions = config %d version %d, want 3 and 7",
			alpha.ConfigVersion, alpha.Version)
	}
	if alpha.ETag != `"site:alpha:7"` {
		t.Errorf("alpha etag = %q, want %q", alpha.ETag, `"site:alpha:7"`)
	}
	if !alpha.TLS || !alpha.ForceHTTPS || alpha.HSTS {
		t.Errorf("alpha switches = tls %v force_https %v hsts %v", alpha.TLS, alpha.ForceHTTPS, alpha.HSTS)
	}
	if alpha.PHPVersion != "8.3" || alpha.Template != "php" || alpha.TemplateVersion != 2 {
		t.Errorf("alpha template = %q v%d php %q", alpha.Template, alpha.TemplateVersion, alpha.PHPVersion)
	}
	if !alpha.CreatedAt.Equal(siteTestCreated.Add(2*time.Hour)) ||
		!alpha.UpdatedAt.Equal(siteTestCreated.Add(3*time.Hour)) {
		t.Errorf("alpha times = %v / %v", alpha.CreatedAt, alpha.UpdatedAt)
	}

	beta := list.Items[1]
	if beta.Version != 2 || beta.ConfigVersion != 1 || beta.ETag != `"site:beta:2"` {
		t.Errorf("beta versions = %d/%d etag %q", beta.Version, beta.ConfigVersion, beta.ETag)
	}
	if len(beta.Domains) != 0 {
		t.Errorf("beta domains = %v, want empty", beta.Domains)
	}
}

// TestAPISitesListBrokenDomains is the read relaxation: a domains value that is
// not JSON yields an empty array, and the encoding is [] rather than null so a
// client can map over it.
func TestAPISitesListBrokenDomains(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, `"domains":null`) {
		t.Fatalf("a broken domains cell serialized as null: %s", body)
	}
	for _, item := range dataAs[agentapi.SiteList](t, envelopeOf(t, rec)).Items {
		if item.ID == "gamma" && (item.Domains == nil || len(item.Domains) != 0) {
			t.Fatalf("gamma domains = %v, want an empty non-nil array", item.Domains)
		}
	}
}

func TestAPISiteGet(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites+"/alpha", apiTestToken, "req_client_0003")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	site := dataAs[agentapi.Site](t, envelopeOf(t, rec))
	if site.ID != "alpha" || site.ETag != `"site:alpha:7"` || site.Version != 7 {
		t.Fatalf("site = %+v", site)
	}
	if got := rec.Header().Get("ETag"); got != site.ETag {
		t.Fatalf("ETag header = %q, body etag = %q", got, site.ETag)
	}
}

func TestAPISiteGetNotModified(t *testing.T) {
	fx := newSiteFixture(t)
	req := httptest.NewRequest(http.MethodGet, apiPathSites+"/alpha", nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("If-None-Match", `"site:alpha:7"`)
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304 (%s)", rec.Code, rec.Body)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 carried a body: %s", rec.Body)
	}
}

func TestAPISiteGetNotFound(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites+"/nope", apiTestToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "site_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

// A deeper path that is not one of the child routes must stay a 404, not be
// read as a site whose id contains a slash.
func TestAPISiteSubpathIsNotFound(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites+"/alpha/widgets", apiTestToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

// TestAPISitesUnavailable is the fail-closed path: no agent DB, no sites. An
// empty list would read as "this node has no sites".
func TestAPISitesUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, path := range []string{apiPathSites, apiPathSites + "/alpha"} {
		rec := apiDo(t, s, http.MethodGet, path, apiTestToken, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503 (%s)", path, rec.Code, rec.Body)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "sites_unavailable" {
			t.Fatalf("%s envelope = %+v", path, env)
		}
	}
}

func TestAPISitesMethodNotAllowed(t *testing.T) {
	fx := newSiteFixture(t)
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPut, apiPathSites, "GET, HEAD, POST"},
		{http.MethodPatch, apiPathSites, "GET, HEAD, POST"},
		// PUT and DELETE are real routes on the item since P3b-4/P3b-6, so
		// the disallowed methods are the remaining ones and the Allow list
		// names both.
		{http.MethodPost, apiPathSites + "/alpha", "GET, HEAD, PUT, DELETE"},
		{http.MethodPatch, apiPathSites + "/alpha", "GET, HEAD, PUT, DELETE"},
	} {
		rec := apiDo(t, fx.s, tc.method, tc.path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s status = %d, want 405 (%s)", tc.method, tc.path, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s %s envelope = %+v", tc.method, tc.path, env)
		}
	}
}

// Authentication runs before routing, so an unauthenticated write is 401 and
// never learns that the endpoint exists.
func TestAPISitesWriteWithoutTokenIsUnauthenticated(t *testing.T) {
	fx := newSiteFixture(t)
	for _, path := range []string{apiPathSites, apiPathSites + "/alpha"} {
		rec := apiDo(t, fx.s, http.MethodPost, path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401 (%s)", path, rec.Code, rec.Body)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "unauthenticated" {
			t.Fatalf("%s envelope = %+v", path, env)
		}
	}
}

// TestAPISitesListLayoutFromSiteOptions: when the agent has a SiteManager, the
// list reports that manager's layout rather than the process defaults, so the
// paths a panel form shows are the ones the agent actually writes.
func TestAPISitesListLayoutFromSiteOptions(t *testing.T) {
	fx := newSiteFixture(t)
	fx.s.agent.site = NewSiteManager(SiteOptions{
		WebRoot: "/srv/www", ConfDir: "/srv/site-conf",
	}, nil)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.SiteList](t, envelopeOf(t, rec))
	if list.WebRoot != "/srv/www" || list.ConfDir != "/srv/site-conf" {
		t.Fatalf("layout = %q / %q, want the SiteManager options",
			list.WebRoot, list.ConfDir)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
