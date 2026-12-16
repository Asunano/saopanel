package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

// doAppWrite sends one app mutation as an authenticated principal with the
// browser headers a write may carry, so the approval actor and the whitelist
// are both testable.
func doAppWrite(t *testing.T, h http.Handler, path, body string,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: "alice", Role: "admin"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// TestAgentAppsReadShapes pins both address shapes for the installed-app
// ledger. The agent owns the ledger and its ETag, so the panel forwards the
// read and copies the validator rather than deriving one itself.
func TestAgentAppsReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/apps", "/v1/apps", ""},
		{"/api/nodes/n1/v1/apps", "/v1/apps", ""},
		{"/api/v1/apps/alpha", "/v1/apps/alpha", ""},
		{"/api/nodes/n1/v1/apps/alpha", "/v1/apps/alpha", ""},
		{"/api/v1/apps/alpha?include=config", "/v1/apps/alpha", "include=config"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{}}`),
				ETag:        `"app:alpha:3"`,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"If-None-Match":    `"app:alpha:2"`,
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
				"X-Approval-Token": "browser-token",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.req.Path != tc.wantPath {
				t.Fatalf("path = %q calls = %d, want %q", client.req.Path, client.calls, tc.wantPath)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if got := client.req.Header.Get("If-None-Match"); got != `"app:alpha:2"` {
				t.Fatalf("If-None-Match forwarded = %q", got)
			}
			if client.req.Approval != nil {
				t.Fatalf("read carried approval %+v", client.req.Approval)
			}
			if client.req.Header.Get("X-Approval-Token") != "" {
				t.Fatal("read forwarded the browser approval header")
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			if got := rec.Header().Get("ETag"); got != `"app:alpha:3"` {
				t.Fatalf("etag = %q", got)
			}
		})
	}
}

// TestAgentAppsReadNotModified keeps the agent's 304 bodyless: the validator
// decides, and the panel neither reads the ledger nor invents a body.
func TestAgentAppsReadNotModified(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusNotModified,
		ETag:   `"app:alpha:3"`,
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/apps/alpha",
		map[string]string{"If-None-Match": `"app:alpha:3"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"app:alpha:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := client.req.Header.Get("If-None-Match"); got != `"app:alpha:3"` {
		t.Fatalf("If-None-Match forwarded = %q", got)
	}
}

// appActionCase is one row of the lifecycle table: the request, the agent path
// it must become, the tool the approval names and the body the hash binds.
type appActionCase struct {
	action, agentPath, tool, body string
}

// agentAppActionCases is the whole §9.3 action table. The split is what the
// agent's route checks: the install family owns the version directory, the
// lifecycle family only the unit of an existing row.
var agentAppActionCases = []appActionCase{
	{"install", "/v1/apps/alpha/install", "apps.install", `{"version":"1.27.0"}`},
	{"upgrade", "/v1/apps/alpha/upgrade", "apps.install", `{"version":"1.28.0"}`},
	{"uninstall", "/v1/apps/alpha/uninstall", "apps.install", ""},
	{"start", "/v1/apps/alpha/start", "apps.lifecycle", ""},
	{"stop", "/v1/apps/alpha/stop", "apps.lifecycle", `{"graceful":true}`},
	{"reload", "/v1/apps/alpha/reload", "apps.lifecycle", ""},
}

const agentAppAcceptedBody = `{"ok":true,"data":{"job_id":"job_7","status":"queued"}}`

// TestAgentAppsLifecycleWrites pins the six actions: exact POST route, the
// approval tool/risk/actor the agent checks, the raw body forwarded byte for
// byte (empty included), and the panel's own Location for the queued job.
func TestAgentAppsLifecycleWrites(t *testing.T) {
	for _, tc := range agentAppActionCases {
		t.Run(tc.action, func(t *testing.T) { checkAppAction(t, tc) })
	}
}

// checkAppAction sends one action and pins the request, the approval and the
// answer: the panel's contract is what it puts on the agent wire.
func checkAppAction(t *testing.T, tc appActionCase) {
	t.Helper()
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusAccepted,
		Body:        []byte(agentAppAcceptedBody),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAppWrite(t, h, "/api/v1/apps/alpha/"+tc.action, tc.body,
		map[string]string{
			"Content-Type":     "application/json",
			"If-Match":         `"app:alpha:3"`,
			"Idempotency-Key":  "app-" + tc.action + "-1",
			"X-Approval-Token": "browser-token",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
		})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
	if client.req.Method != http.MethodPost || client.req.Path != tc.agentPath {
		t.Fatalf("request = %s %s, want POST %s",
			client.req.Method, client.req.Path, tc.agentPath)
	}
	if got := string(client.req.BodyBytes); got != tc.body {
		t.Fatalf("body bytes = %q, want %q", got, tc.body)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != tc.tool || ap.Risk != bff.ApprovalRiskWrite ||
		ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want tool %q write n1/alice", ap, tc.tool)
	}
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("browser approval header forwarded: %q", got)
	}
	if got := client.req.Header.Get("If-Match"); got != `"app:alpha:3"` {
		t.Fatalf("If-Match forwarded = %q", got)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "app-"+tc.action+"-1" {
		t.Fatalf("Idempotency-Key forwarded = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("Location"); got != "/api/v1/jobs/job_7" {
		t.Fatalf("Location = %q, want the panel job path", got)
	}
	if rec.Body.String() != agentAppAcceptedBody {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
}

// TestAgentAppsWriteNodeShapeLocation: an explicit-node write must point at
// that node's job, not at the home shape, which could read another machine.
func TestAgentAppsWriteNodeShapeLocation(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusAccepted,
		Body:        []byte(agentAppAcceptedBody),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAppWrite(t, h, "/api/nodes/n1/v1/apps/alpha/install", `{}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/apps/alpha/install" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if got := rec.Header().Get("Location"); got != "/api/nodes/n1/v1/jobs/job_7" {
		t.Fatalf("Location = %q, want the node job path", got)
	}
}

// TestAgentAppsLocationRejectsForeignID keeps the synthesized Location from
// echoing a body the agent would not have produced: an id outside the job-id
// alphabet earns a 202 with no Location, never a header a client cannot follow.
func TestAgentAppsLocationRejectsForeignID(t *testing.T) {
	for _, body := range []string{
		`{"ok":true,"data":{"job_id":"../etc"}}`,
		`{"ok":true,"data":{}}`,
		`not json`,
	} {
		t.Run(body, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusAccepted,
				Body:        []byte(body),
				ContentType: "application/json",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAppWrite(t, h, "/api/v1/apps/alpha/start", "", nil)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Location"); got != "" {
				t.Fatalf("Location = %q, want none", got)
			}
		})
	}
}

// TestAgentAppsWriteRejects is the exact-route guard: an unknown method, path
// or action word under the app domain must never become a buffered read or an
// approval for a different action.
func TestAgentAppsWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/apps"},
		{http.MethodPost, "/api/v1/apps/"},
		{http.MethodPost, "/api/v1/apps/alpha"},
		{http.MethodPost, "/api/v1/apps/alpha/install/"},
		{http.MethodPost, "/api/v1/apps/alpha/install/extra"},
		{http.MethodPost, "/api/v1/apps//install"},
		{http.MethodPost, "/api/v1/apps/./start"},
		{http.MethodPost, "/api/v1/apps/../start"},
		{http.MethodPost, "/api/v1/apps/alpha/reboot"},
		{http.MethodPut, "/api/v1/apps/alpha/start"},
		{http.MethodPatch, "/api/v1/apps/alpha/reload"},
		{http.MethodDelete, "/api/v1/apps/alpha/uninstall"},
		{http.MethodPost, "/api/v1/apps/alpha%2Fbeta/start"},
		{http.MethodPost, "/api/v1/apps/%2E%2E/start"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(""))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// TestAgentAppIDSegment covers the one-segment rule directly: a percent-escaped
// slash is not an app id, and a decoded dot segment is refused even when it
// arrived escaped.
func TestAgentAppIDSegment(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		id      string
		ok      bool
	}{
		{"alpha", false, "alpha", true},
		{"nginx-1.27", false, "nginx-1.27", true},
		{"alpha%2D1", true, "alpha-1", true},
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"alpha%2Fbeta", true, "", false},
		{"alpha\\beta", false, "", false},
		{"%", false, "%", true},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			id, ok := agentAppIDSegment(tc.segment, tc.escaped)
			if ok != tc.ok || id != tc.id {
				t.Fatalf("agentAppIDSegment(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, id, ok, tc.id, tc.ok)
			}
		})
	}
}

// TestAgentAppsNoHomeNode keeps the /api/v1 shape fail-closed: without a home
// node the panel cannot know which node's appstore is meant, so it answers 409
// before reaching the BFF.
func TestAgentAppsNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/apps", ""},
		{http.MethodGet, "/api/v1/apps/alpha", ""},
		{http.MethodPost, "/api/v1/apps/alpha/install", `{"version":"1.27.0"}`},
		{http.MethodPost, "/api/v1/apps/alpha/stop", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			var rec *httptest.ResponseRecorder
			if tc.method == http.MethodGet {
				rec = doProxy(t, h, tc.method, tc.path, nil)
			} else {
				rec = doAppWrite(t, h, tc.path, tc.body, nil)
			}
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "node_required" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// TestAgentAppsAgent401IsUnavailable: the browser session is still valid; only
// the panel's node credential is not, so the agent's 401 is the panel's 503.
func TestAgentAppsAgent401IsUnavailable(t *testing.T) {
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/apps", ""},
		{http.MethodGet, "/api/v1/apps/alpha", ""},
		{http.MethodPost, "/api/v1/apps/alpha/install", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
			h := newInventoryHandler(newProxyNodes(), client)
			var rec *httptest.ResponseRecorder
			if tc.method == http.MethodGet {
				rec = doProxy(t, h, tc.method, tc.path, nil)
			} else {
				rec = doAppWrite(t, h, tc.path, tc.body, nil)
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
		})
	}
}
