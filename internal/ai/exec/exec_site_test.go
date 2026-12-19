package exec

// The site skills against the agent's routes: create, apply, preview, certify,
// list and read. Every assertion is about the method, path, approval and body
// the tool actually put on the wire.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func TestSiteToolsMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if c.method == http.MethodGet {
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"version":3}}`)}
		}
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"id":"shop","domains":["shop.example.com"]}}`)}
	}}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.create",
		`{"domains":["shop.example.com"],"runtime":"php","php_version":"8.2"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/sites" {
		t.Fatalf("create call = %s %s", c.method, c.path)
	}
	if c.approval == nil || c.approval.Tool != "sites.create" || c.approval.Risk != "write" {
		t.Fatalf("create approval = %+v", c.approval)
	}
	if !strings.Contains(string(c.body), `"runtime":"php"`) {
		t.Fatalf("create body = %s", c.body)
	}
	if _, err := ts.invoke(t, "site.apply",
		`{"id":"shop","domains":["shop.example.com"],"runtime":"static"}`); err != nil {
		t.Fatal(err)
	}
	if got := l.calls[len(l.calls)-2]; got.method != http.MethodGet || got.path != "/v1/sites/shop" {
		t.Fatalf("version read = %s %s", got.method, got.path)
	}
	put := l.last()
	if put.method != http.MethodPut || put.path != "/v1/sites/shop" {
		t.Fatalf("apply call = %s %s", put.method, put.path)
	}
	if put.approval == nil || put.approval.Tool != "sites.update" {
		t.Fatalf("apply approval = %+v", put.approval)
	}
	if !strings.Contains(string(put.body), `"expected_version":3`) {
		t.Fatalf("apply body = %s", put.body)
	}
}

func TestSiteCertAndPreviewMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.cert.issue",
		`{"id":"shop","email":"ops@example.com"}`); err != nil {
		t.Fatal(err)
	}
	cert := l.last()
	if cert.path != "/v1/sites/shop/certificates" || cert.approval.Tool != "sites.certificate.issue" {
		t.Fatalf("cert call = %s %+v", cert.path, cert.approval)
	}
	// Preview writes nothing and spends no approval.
	if _, err := ts.invoke(t, "site.preview", `{"domains":["a.example.com"]}`); err != nil {
		t.Fatal(err)
	}
	prev := l.last()
	if prev.path != "/v1/sites/preview" || prev.approval != nil {
		t.Fatalf("preview call = %s %+v", prev.path, prev.approval)
	}
	// A proxy site without an upstream is refused before any call is made.
	before := len(l.calls)
	if _, err := ts.invoke(t, "site.create", `{"domains":["p.example.com"],"runtime":"proxy"}`); err == nil {
		t.Fatal("proxy site without upstream was accepted")
	}
	if len(l.calls) != before {
		t.Fatalf("a rejected tool still called the node")
	}
}

func TestSiteCreateSendsIfNoneMatchPrecondition(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.create", `{"domains":["shop.example.com"]}`); err != nil {
		t.Fatal(err)
	}
	create := l.last()
	// POST /v1/sites is a create-only route: without this header the agent
	// answers 428 precondition_required and the approval is spent for nothing.
	if got := create.header.Get("If-None-Match"); got != "*" {
		t.Fatalf("site.create If-None-Match = %q, want *", got)
	}
	if got := create.header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("site.create Content-Type = %q, want application/json", got)
	}
	if _, err := ts.invoke(t, "site.preview", `{"domains":["shop.example.com"]}`); err != nil {
		t.Fatal(err)
	}
	if got := l.last().header.Get("If-None-Match"); got != "" {
		t.Fatalf("site.preview sent If-None-Match %q; preview creates nothing", got)
	}
}

func TestSiteIDDerivation(t *testing.T) {
	long := ("a" + strings.Repeat("b", 62) + ".") + ("c" + strings.Repeat("d", 62) + ".") + ("e" + strings.Repeat("f", 62) + ".") + strings.Repeat("g", 59)
	cases := []struct{ name, domain, want string }{
		{"domain kept with dots", "saopanel.losn.cc", "saopanel.losn.cc"},
		{"case folds", "Saopanel.LOSN.cc", "saopanel.losn.cc"},
		{"ipv4 kept", "106.52.84.51", "106.52.84.51"},
		{"trailing dot trims", "  Example.COM.  ", "example.com"},
		{"digits survive", "web01.example.com", "web01.example.com"},
		{"long valid domain kept", long, long},
		{"underscore is invalid", "a__b.example.com", ""},
		{"no ascii left", "例子.中国", ""},
		{"empty domain", "", ""},
		{"punctuation only", "...", ""},
	}
	for _, tc := range cases {
		if got := deriveSiteID(tc.domain); got != tc.want {
			t.Errorf("%s: deriveSiteID(%q) = %q, want %q", tc.name, tc.domain, got, tc.want)
		}
	}
}

func TestSiteIDArgDerivesOrExplains(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)

	// An omitted id is derived from the primary domain and sent in the body.
	if _, err := ts.invoke(t, "site.create", `{"domains":["saopanel.losn.cc"]}`); err != nil {
		t.Fatal(err)
	}
	if body := string(l.last().body); !strings.Contains(body, `"id":"saopanel.losn.cc"`) {
		t.Fatalf("create body did not carry the derived id: %s", body)
	}
	// Preview derives it too: the agent requires an id there as well.
	if _, err := ts.invoke(t, "site.preview", `{"domains":["Blog.Example.com"]}`); err != nil {
		t.Fatal(err)
	}
	if body := string(l.last().body); !strings.Contains(body, `"id":"blog.example.com"`) {
		t.Fatalf("preview body did not carry the derived id: %s", body)
	}

	// An explicit domain id is the normal shape now.
	if _, err := ts.invoke(t, "site.create", `{"id":"saopanel.losn.cc","domains":["saopanel.losn.cc"]}`); err != nil {
		t.Fatalf("explicit domain id = %v", err)
	}

	// An invalid explicit id is refused before the node sees it, and the refusal
	// names the id derived from the domain.
	before := len(l.calls)
	_, err := ts.invoke(t, "site.create", `{"id":"bad id","domains":["saopanel.losn.cc"]}`)
	want := `args_invalid: id must be a lowercase domain or name (letters, digits, dots or hyphens, max 253); omit it to derive "saopanel.losn.cc" from the domain`
	if err == nil || err.Error() != want {
		t.Fatalf("invalid explicit id = %v, want %q", err, want)
	}
	if len(l.calls) != before {
		t.Fatal("an invalid id still called the node")
	}

	// A domain with no ASCII left cannot name a site, so the id is required.
	_, err = ts.invoke(t, "site.preview", `{"domains":["例子.中国"]}`)
	if err == nil || !strings.Contains(err.Error(), "cannot derive a site id") {
		t.Fatalf("underivable domain = %v", err)
	}
	if len(l.calls) != before {
		t.Fatal("an underivable id still called the node")
	}
}

// siteListBody is the agent's answer to GET /v1/sites.
const siteListBody = `{"ok":true,"data":{"items":[
		{"id":"a","domains":["a.example.com"]},
		{"id":"b","domains":["b.example.com"]},
		{"id":"c","domains":["c.example.com"]}],
		"has_more":false,"web_root":"/opt/saopanel/www","conf_dir":"/etc/nginx/sites"}}`

func TestSiteListAndGetMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if c.path == "/v1/sites" {
			return agentlink.Response{Status: http.StatusOK, Body: []byte(siteListBody)}
		}
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"id":"b","version":2}}`)}
	}}
	ts := newToolset(t, l)

	assertSiteListReads(t, l, ts)
	assertSiteGetReads(t, l, ts)
}

// assertSiteListReads checks the list route and its panel-side paging: the
// agent call stays the same no matter how the page is sliced.
func assertSiteListReads(t *testing.T, l *fakeLink, ts toolset) {
	t.Helper()
	v, err := ts.invoke(t, "site.list", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/sites" || c.query != "" {
		t.Fatalf("list call = %s %s?%s", c.method, c.path, c.query)
	}
	if c.approval != nil {
		t.Fatalf("list spent an approval: %+v", c.approval)
	}
	page, ok := v.(siteListPage)
	if !ok {
		t.Fatalf("list answer = %T", v)
	}
	if page.Total != 3 || len(page.Items) != 3 || page.HasMore || page.Offset != 0 {
		t.Fatalf("list page = %+v", page)
	}
	if page.WebRoot != "/opt/saopanel/www" || page.ConfDir != "/etc/nginx/sites" {
		t.Fatalf("list layout = %+v", page)
	}

	// limit/offset are panel-side: the agent call stays the same.
	v, err = ts.invoke(t, "site.list", `{"limit":1,"offset":1}`)
	if err != nil {
		t.Fatal(err)
	}
	page = v.(siteListPage)
	if len(page.Items) != 1 || page.Offset != 1 || !page.HasMore || page.Total != 3 {
		t.Fatalf("paged list = %+v", page)
	}
	if c := l.last(); c.path != "/v1/sites" || c.query != "" {
		t.Fatalf("paged list call = %s?%s", c.path, c.query)
	}
	if _, err := ts.invoke(t, "site.list", `{"limit":0}`); err == nil {
		t.Fatal("limit=0 accepted")
	}
}

// assertSiteGetReads checks the read route and that a domain is refused as an
// id before the node sees it.
func assertSiteGetReads(t *testing.T, l *fakeLink, ts toolset) {
	t.Helper()
	v, err := ts.invoke(t, "site.get", `{"id":"b"}`)
	if err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/sites/b" || c.query != "" || c.approval != nil {
		t.Fatalf("get call = %s %s?%s %+v", c.method, c.path, c.query, c.approval)
	}
	if len(c.body) != 0 {
		t.Fatalf("get sent a body: %s", c.body)
	}
	if data, ok := v.(json.RawMessage); !ok || !strings.Contains(string(data), `"version":2`) {
		t.Fatalf("get answer = %#v", v)
	}

	// A malformed id is refused before the node sees it.
	before := len(l.calls)
	if _, err := ts.invoke(t, "site.get", `{"id":"bad id"}`); err == nil ||
		!strings.Contains(err.Error(), "id must be a lowercase domain or name") {
		t.Fatalf("invalid id = %v", err)
	}
	if len(l.calls) != before {
		t.Fatal("an invalid get id still called the node")
	}
}

// TestSiteIDMatchesTheAgentContract is F3: the panel's cheap check must be
// the agent's rule, so a shape the agent would refuse never reaches an
// approval card. The agent's id pattern is `^[a-z0-9][a-z0-9-]{0,31}$`
// (internal/site/model.go): the first character must be a letter or a digit.
func TestSiteIDMatchesTheAgentContract(t *testing.T) {
	ok := []string{"shop", "s", "0", "web-01", "shop.example.com", "106.52.84.51",
		"www.baidu.com", "a" + strings.Repeat("b", 31)}
	bad := []string{"-shop", "-", "--", "a" + strings.Repeat("b", 253), "sh op",
		"shop_x", "shop-", "999.1.1.1", "a..b"}
	for _, id := range ok {
		if _, err := siteID(id); err != nil {
			t.Errorf("siteID(%q) = %v, want it accepted", id, err)
		}
	}
	for _, id := range bad {
		if _, err := siteID(id); err == nil {
			t.Errorf("siteID(%q) was accepted, want the agent's refusal", id)
		}
	}
	// The refusal reaches the model before the node is asked: an id the agent
	// would reject must not spend a human approval.
	l := &fakeLink{}
	ts := newToolset(t, l)
	before := len(l.calls)
	if _, err := ts.invoke(t, "site.create",
		`{"id":"-shop","domains":["shop.example.com"]}`); err == nil {
		t.Fatal("a leading hyphen id was accepted")
	}
	if len(l.calls) != before {
		t.Fatal("an invalid id still called the node")
	}
}
