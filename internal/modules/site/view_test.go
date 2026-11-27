package site

// The read side: what the page shows, and the probe that proves it.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// TestListAnnotatesAgainstTheDump: the three states are the page's whole value.
func TestListAnnotatesAgainstTheDump(t *testing.T) {
	st := newFakeStore()
	for id, domain := range map[string]string{"blog": "example.com", "shop": "shop.example", "docs": "docs.example"} {
		v, err := sitemodel.Normalize(sitemodel.Site{ID: id, Domains: []string{domain}}, paths.WWW())
		if err != nil {
			t.Fatal(err)
		}
		st.rows[id] = v
	}
	c := &fakeCaller{dump: `# configuration file ` + paths.SiteConfFile("blog") + `:
server {
    listen 80;
    server_name example.com;
    root ` + paths.SiteRoot("blog") + `;
}
# configuration file /etc/nginx/conf.d/legacy.conf:
server {
    listen 80;
    server_name shop.example;
}
`}
	m := newTestModule(t, st, c)
	res, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Nginx.OK {
		t.Fatalf("nginx state = %+v", res.Nginx)
	}
	got := map[string]sitemodel.Site{}
	for _, v := range res.Sites {
		got[v.ID] = v
	}
	if got["blog"].NginxState != "managed" || !got["blog"].InNginx {
		t.Fatalf("blog = %+v", got["blog"])
	}
	if got["shop"].NginxState != "unmanaged" || got["shop"].Conflict == "" {
		t.Fatalf("shop = %+v", got["shop"])
	}
	if got["docs"].NginxState != "missing" {
		t.Fatalf("docs = %+v", got["docs"])
	}
}

// TestListWithoutANodeStillLists: the model is the panel's; only the annotation
// needs the host. A panel that hid its own rows when the agent was down would
// look like data loss.
func TestListWithoutANodeStillLists(t *testing.T) {
	st := newFakeStore()
	v, _ := sitemodel.Normalize(wantSite(), paths.WWW())
	st.rows["blog"] = v
	m := newTestModule(t, st, nil)
	res, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sites) != 1 {
		t.Fatalf("sites = %d", len(res.Sites))
	}
	if res.Nginx.OK || res.Nginx.Code != CodeNoAgent {
		t.Fatalf("nginx state = %+v", res.Nginx)
	}
	if _, _, err := m.Save(context.Background(), wantSite()); err == nil {
		t.Fatal("a write succeeded with no node to perform it")
	}
}

// TestListDifferentPortIsNotAConflict: two vhosts may share a name on
// different ports. A site published on 80 is not taken over by a block that
// only listens on 8080.
func TestListDifferentPortIsNotAConflict(t *testing.T) {
	st := newFakeStore()
	v, _ := sitemodel.Normalize(sitemodel.Site{ID: "blog", Domains: []string{"example.com"}}, paths.WWW())
	st.rows["blog"] = v
	c := &fakeCaller{dump: `# configuration file /etc/nginx/conf.d/other.conf:
server {
    listen 8080;
    server_name example.com;
}
`}
	m := newTestModule(t, st, c)
	res, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := res.Sites[0]
	if got.NginxState != "missing" || got.Conflict != "" {
		t.Fatalf("a different port was treated as a conflict: %+v", got)
	}
}

// TestListSameFileTwoBlocksIsOneSite: an HTTP+TLS site is one file with two
// server blocks, not two sites.
func TestListSameFileTwoBlocksIsOneSite(t *testing.T) {
	st := newFakeStore()
	v, _ := sitemodel.Normalize(sitemodel.Site{ID: "blog", Domains: []string{"example.com"}}, paths.WWW())
	v.TLS = true
	st.rows["blog"] = v
	c := &fakeCaller{dump: `# configuration file ` + paths.SiteConfFile("blog") + `:
server {
    listen 80;
    server_name example.com;
}
server {
    listen 443 ssl;
    server_name example.com;
}
`}
	m := newTestModule(t, st, c)
	res, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := res.Sites[0]
	if got.NginxState != "managed" || !got.InNginx || got.Conflict != "" {
		t.Fatalf("the two-block site was misread: %+v", got)
	}
}

// TestProbeUsesTheSitesOwnHost: the probe answers "did nginx pick my file up",
// so it must send the site's Host, and it must not follow a redirect.
func TestProbeUsesTheSitesOwnHost(t *testing.T) {
	var gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	st := newFakeStore()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog"),
		Runtime: sitemodel.RuntimeStatic, Listen: port}
	m := newTestModule(t, st, &fakeCaller{readCode: "nginx_missing"})
	p, err := m.Probe(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if gotHost != "example.com" {
		t.Fatalf("host header = %q, want example.com", gotHost)
	}
	if !p.OK || p.Status != 200 {
		t.Fatalf("probe = %+v", p)
	}
}

// TestProbeReportsARefusal: 403 is a real answer (an empty root), not an error,
// and the page has to show it as a status rather than as a broken probe.
func TestProbeReportsARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	st := newFakeStore()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog"),
		Runtime: sitemodel.RuntimeStatic, Listen: port}
	m := newTestModule(t, st, &fakeCaller{readCode: "nginx_missing"})
	p, err := m.Probe(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if p.OK || p.Status != 403 {
		t.Fatalf("probe = %+v", p)
	}
}

// TestPreviewDoesNotTouchTheHost.
func TestPreviewDoesNotTouchTheHost(t *testing.T) {
	c := &fakeCaller{readCode: "nginx_missing"}
	m := newTestModule(t, newFakeStore(), c)
	conf, err := m.Preview(context.Background(), "blog", wantSite())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "listen 80;") {
		t.Fatalf("conf = %q", conf)
	}
	if len(c.calls) != 0 {
		t.Fatalf("preview called the host: %v", c.calls)
	}
}
