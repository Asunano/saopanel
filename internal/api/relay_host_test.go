package api

// P8-4b2b Host-based Relay-Panel: an inbound Host that matches a node's
// relay_host is proxied to that node's public_url with the path unchanged.
// These tests pin the Host match, the target (never request-provided), the
// master-gate bypass, and the fact that response Location/cookies are no longer
// rewritten: the secondary panel owns its own origin.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const testRelayHost = "relay-b.example.com"

// relaySeen is the one request the fake secondary panel received.
type relaySeen struct {
	method   string
	path     string
	rawQuery string
	host     string
	header   http.Header
	cookie   string
}

type relayCapture struct {
	mu   sync.Mutex
	seen []relaySeen
}

func (c *relayCapture) handler(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.seen = append(c.seen, relaySeen{
		method:   r.Method,
		path:     r.URL.Path,
		rawQuery: r.URL.RawQuery,
		host:     r.Host,
		header:   r.Header.Clone(),
		cookie:   r.Header.Get("Cookie"),
	})
	c.mu.Unlock()

	if r.URL.Query().Get("absolute") == "1" {
		w.Header().Set("Location", "http://"+r.Host+"/login?from=abs")
		w.WriteHeader(http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Location", "/dashboard?from=rel")
	w.Header().Set("Set-Cookie", "b_session=b-session; Path=/; HttpOnly; SameSite=Lax")
	w.Header().Add("Set-Cookie", "b_csrf=b-csrf; Path=/; Secure")
	w.WriteHeader(http.StatusFound)
	_, _ = io.WriteString(w, "<p>secondary</p>")
}

func (c *relayCapture) last(t *testing.T) relaySeen {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) == 0 {
		t.Fatal("the secondary panel received no request")
	}
	return c.seen[len(c.seen)-1]
}

func (c *relayCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seen)
}

// newHostRelayFixture creates one Relay-Panel node: relay_host names the entry
// and public_url is the proxy target (optionally under publicPath).
func newHostRelayFixture(t *testing.T, publicPath string) (http.Handler, *http.Cookie, *relayCapture, *httptest.Server) {
	t.Helper()
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	capture := &relayCapture{}
	upstream := httptest.NewServer(http.HandlerFunc(capture.handler))
	t.Cleanup(upstream.Close)
	enableHostRelay(t, h, admin, "n1", testRelayHost, upstream.URL+publicPath)
	return h, admin, capture, upstream
}

func enableHostRelay(t *testing.T, h http.Handler, admin *http.Cookie, id, host, target string) {
	t.Helper()
	body := fmt.Sprintf(`{"mode":"relay","relay_host":%q,"public_url":%q}`, host, target)
	if rec := doJSON(t, h, http.MethodPut, "/api/nodes/"+id+"/entry-mode", body, admin, ""); rec.Code != http.StatusOK {
		t.Fatalf("set relay panel %s = %d: %s", id, rec.Code, rec.Body.String())
	}
}

func relayHostGet(t *testing.T, h http.Handler, host, path string, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRelayHostProxiesWholeRequest(t *testing.T) {
	h, admin, capture, _ := newHostRelayFixture(t, "/saopanel/")

	session := &http.Cookie{Name: "b_session", Value: "relay-session"}
	rec := relayHostGet(t, h, "RELAY-B.EXAMPLE.COM:8443", "/api/auth/session?q=1",
		[]*http.Cookie{admin, session},
		map[string]string{
			"X-Forwarded-For":    "1.2.3.4",
			"X-Forwarded-Host":   "evil.example.com",
			"X-Forwarded-Prefix": "/relay/n1",
			"Authorization":      "Bearer b-token",
			"Accept":             "text/html",
		})
	if rec.Code != http.StatusFound {
		t.Fatalf("relay = %d: %s", rec.Code, rec.Body.String())
	}

	seen := capture.last(t)
	if seen.method != http.MethodGet || seen.path != "/saopanel/api/auth/session" || seen.rawQuery != "q=1" {
		t.Fatalf("upstream saw %s %s?%s", seen.method, seen.path, seen.rawQuery)
	}
	assertRelayForwarding(t, seen, admin)

	// Response redirects and cookies are the secondary panel's own and stay
	// untouched; the browser resolves them against the relay Host.
	if loc := rec.Header().Get("Location"); loc != "/dashboard?from=rel" {
		t.Fatalf("Location = %q", loc)
	}
	raw := rec.Header().Values("Set-Cookie")
	if len(raw) != 2 || !strings.HasPrefix(raw[0], "b_session=b-session; Path=/;") {
		t.Fatalf("Set-Cookie = %v", raw)
	}
	if body := rec.Body.String(); body != "<p>secondary</p>" {
		t.Fatalf("body = %q", body)
	}
}

// assertRelayForwarding pins the Host/forwarded-header/cookie contract that
// makes the secondary panel believe it is on its own origin.
func assertRelayForwarding(t *testing.T, seen relaySeen, admin *http.Cookie) {
	t.Helper()
	// The browser's origin is the relay Host, so the secondary panel sees it,
	// not its internal target and not the spoofed X-Forwarded-Host.
	if seen.host != "RELAY-B.EXAMPLE.COM:8443" {
		t.Fatalf("upstream Host = %q, want the relay Host", seen.host)
	}
	if got := seen.header.Get("X-Forwarded-Host"); got != "RELAY-B.EXAMPLE.COM:8443" {
		t.Fatalf("X-Forwarded-Host = %q", got)
	}
	if got := seen.header.Get("X-Forwarded-For"); got != "192.0.2.1" {
		t.Fatalf("X-Forwarded-For = %q, want the client IP (spoof stripped)", got)
	}
	if got := seen.header.Get("X-Forwarded-Proto"); got != "http" {
		t.Fatalf("X-Forwarded-Proto = %q", got)
	}
	if got := seen.header.Get("X-Forwarded-Prefix"); got != "" {
		t.Fatalf("X-Forwarded-Prefix = %q, want none on a Host-based entry", got)
	}
	// Authorization and cookies belong to the secondary origin now.
	if got := seen.header.Get("Authorization"); got != "Bearer b-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(seen.cookie, "b_session=relay-session") ||
		!strings.Contains(seen.cookie, admin.Name+"="+admin.Value) {
		t.Fatalf("cookies were not passed through: %q", seen.cookie)
	}
}

func TestRelayHostAbsoluteRedirectStaysOnRelayOrigin(t *testing.T) {
	h, _, _, _ := newHostRelayFixture(t, "")

	rec := relayHostGet(t, h, testRelayHost, "/login?absolute=1", nil,
		map[string]string{"Accept": "text/html"})
	// The upstream built the absolute URL from the Host header it received, so
	// the browser can follow it: it already names the relay origin.
	if loc := rec.Header().Get("Location"); loc != "http://"+testRelayHost+"/login?from=abs" {
		t.Fatalf("Location = %q", loc)
	}
}

func TestRelayHostUnknownHostFallsThrough(t *testing.T) {
	h, _, capture, _ := newHostRelayFixture(t, "")

	rec := relayHostGet(t, h, "master.example.com", "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("master healthz = %d: %s", rec.Code, rec.Body.String())
	}

	// A configured relay Host is not an open proxy for another origin: the
	// source address comes from the node row, and an unknown Host never proxies.
	rec = relayHostGet(t, h, "other.example.com", "/api/health", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unknown host /api/health = %d: %s", rec.Code, rec.Body.String())
	}
	if capture.count() != 0 {
		t.Fatalf("unknown host reached the secondary panel %d times", capture.count())
	}
}

func TestRelayHostPathPrefixProxyIsRetired(t *testing.T) {
	h, _, capture, _ := newHostRelayFixture(t, "")

	for _, path := range []string{"/relay", "/relay/", "/relay/n1/api/auth/session", "/relay/n1"} {
		rec := relayHostGet(t, h, "master.example.com", path, nil, nil)
		if rec.Code != http.StatusNotFound || decodedErrorCode(t, rec) != "relay_path_proxy_removed" {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	if capture.count() != 0 {
		t.Fatalf("the retired path proxy still forwarded %d requests", capture.count())
	}
}

func TestRelayHostHasNoMasterGate(t *testing.T) {
	h, _, capture, _ := newHostRelayFixture(t, "")

	// Anonymous and operator-only browser sessions both reach the secondary
	// panel; it runs its own login/2FA/RBAC, so the master adds no gate.
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	for _, cookies := range [][]*http.Cookie{nil, {operator}} {
		rec := relayHostGet(t, h, testRelayHost, "/login", cookies, nil)
		if rec.Code != http.StatusFound {
			t.Fatalf("relay login = %d: %s", rec.Code, rec.Body.String())
		}
	}
	if capture.count() != 2 {
		t.Fatalf("secondary panel saw %d requests, want 2", capture.count())
	}
}

func TestRelayHostRejectsUnusableRows(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2", "n3")
	hosts := map[string]string{
		"n1": "broken-target.example.com",
		"n2": "direct-row.example.com",
		"n3": "missing-target.example.com",
	}
	for id, host := range hosts {
		if _, err := db.SQL().Exec(
			`UPDATE nodes SET relay_host = ? WHERE node_id = ?`, host, id); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	if _, err := db.SQL().Exec(
		`UPDATE nodes SET entry_mode = 'relay', public_url = 'ftp://b.example.com' WHERE node_id = 'n1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(
		`UPDATE nodes SET entry_mode = 'direct', public_url = 'https://b.example.com' WHERE node_id = 'n2'`); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry: %v", err)
	}

	cases := []struct {
		name, host string
		status     int
		code       string
	}{
		{"invalid stored url", hosts["n1"], http.StatusUnprocessableEntity, "invalid_public_url"},
		{"direct row", hosts["n2"], http.StatusNotFound, "relay_panel_unavailable"},
		{"no target", hosts["n3"], http.StatusNotFound, "relay_panel_unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := relayHostGet(t, h, tc.host, "/", nil, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestRelayHostPathStaysUnderTargetBase(t *testing.T) {
	h, _, capture, _ := newHostRelayFixture(t, "/saopanel")

	rec := relayHostGet(t, h, testRelayHost, "/", nil, nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("root = %d: %s", rec.Code, rec.Body.String())
	}
	if seen := capture.last(t); seen.path != "/saopanel/" {
		t.Fatalf("root reached %q, want /saopanel/", seen.path)
	}

	// ".." must not escape the secondary panel's own path prefix.
	rec = relayHostGet(t, h, testRelayHost, "/../secret", nil, nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("traversal status = %d: %s", rec.Code, rec.Body.String())
	}
	if seen := capture.last(t); seen.path != "/saopanel/secret" {
		t.Fatalf("traversal reached %q, want /saopanel/secret", seen.path)
	}
}
