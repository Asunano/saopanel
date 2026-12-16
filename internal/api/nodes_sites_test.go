package api

// P3d-1/P3d-2: site reads keep the ETag proxy; each site write is exact.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

// doAgentSiteWrite sends one site mutation with an authenticated principal so
// the approval actor is testable, and with the headers a site write carries.
func doAgentSiteWrite(t *testing.T, h http.Handler, username, method, path, body string,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if username != "" {
		ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: username, Role: "admin"})
		req = req.WithContext(ctx)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAgentSitesReadHomeNode(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"sites":[]}}`),
		ETag:        `"sites:n1:4"`,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/sites", map[string]string{
		"If-None-Match": `"sites:n1:3"`,
		"Accept":        "application/json",
		"Cookie":        "saopanel_session=secret",
		"Origin":        "https://panel.example",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != http.MethodGet || client.req.Path != "/v1/sites" {
		t.Fatalf("request = %s %s calls=%d", client.req.Method, client.req.Path, client.calls)
	}
	if got := client.req.Header.Get("If-None-Match"); got != `"sites:n1:3"` {
		t.Fatalf("if-none-match = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"sites:n1:4"` {
		t.Fatalf("etag = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"sites":[]}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentSitesReadNotModified(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNotModified, ETag: `"site:blog:2"`}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/sites/blog",
		map[string]string{"If-None-Match": `"site:blog:2"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/sites/blog" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"site:blog:2"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("304 content-type = %q, want none", got)
	}
}

func TestAgentSitesNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/sites", ""},
		{http.MethodPost, "/api/v1/sites", `{"id":"blog"}`},
	} {
		t.Run(tc.method, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			var rec *httptest.ResponseRecorder
			if tc.method == http.MethodGet {
				rec = doProxy(t, h, tc.method, tc.path, nil)
			} else {
				rec = doAgentSiteWrite(t, h, "alice", tc.method, tc.path, tc.body, nil)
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

// siteWriteCase is one row of the site mutation table: the request, the agent
// path it must become, and the approval the panel must mint.
type siteWriteCase struct {
	name, method, path, agentPath, body, tool, risk string
	forward                                         map[string]string
	status                                          int
	etag                                            string
}

// agentSiteWriteCases pins every site mutation: the agent path the panel sends,
// the approval tool/risk/actor it mints, the raw body (the hash binds it) and
// the headers a write may carry.
var agentSiteWriteCases = []siteWriteCase{
	{
		name: "create", method: http.MethodPost, path: "/api/nodes/n1/v1/sites",
		agentPath: "/v1/sites", body: `{"id":"blog","name":"Blog"}`,
		tool: "sites.create", risk: "write",
		forward: map[string]string{
			"If-None-Match": "*", "Idempotency-Key": "idem-create",
			"Content-Type": "application/json",
		},
		status: http.StatusCreated, etag: `"site:blog:1"`,
	},
	{
		name: "update", method: http.MethodPut, path: "/api/v1/sites/blog",
		agentPath: "/v1/sites/blog", body: `{"name":"Blog 2"}`,
		tool: "sites.update", risk: "write",
		forward: map[string]string{
			"If-Match": `"site:blog:1"`, "Idempotency-Key": "idem-update",
			"Content-Type": "application/json",
		},
		status: http.StatusOK, etag: `"site:blog:2"`,
	},
	{
		name: "delete", method: http.MethodDelete, path: "/api/v1/sites/blog",
		agentPath: "/v1/sites/blog", body: `{"confirm":"blog"}`,
		tool: "sites.delete", risk: "destructive",
		forward: map[string]string{
			"If-Match": `"site:blog:2"`, "Idempotency-Key": "idem-delete",
			"Content-Type": "application/json",
		},
		status: http.StatusOK, etag: `"site:blog:3"`,
	},
	{
		name: "version restore", method: http.MethodPost,
		path:      "/api/nodes/n1/v1/sites/blog/versions/3/restore",
		agentPath: "/v1/sites/blog/versions/3/restore", body: `{}`,
		tool: "sites.restore", risk: "write",
		forward: map[string]string{
			"If-Match": `"site:blog:2"`, "Idempotency-Key": "idem-version",
			"Content-Type": "application/json",
		},
		status: http.StatusOK, etag: `"site:blog:4"`,
	},
	{
		name: "trash restore", method: http.MethodPost,
		path: "/api/v1/sites/trash/t-9/restore", agentPath: "/v1/sites/trash/t-9/restore",
		body: `{}`, tool: "sites.restore", risk: "write",
		forward: map[string]string{
			"If-Match": `"trash:t-9:1"`, "Idempotency-Key": "idem-trash-restore",
			"Content-Type": "application/json",
		},
		status: http.StatusOK, etag: `"site:blog:5"`,
	},
	{
		name: "purge", method: http.MethodDelete, path: "/api/v1/sites/trash/t-9",
		agentPath: "/v1/sites/trash/t-9", body: `{"confirm":"t-9"}`,
		tool: "sites.delete", risk: "destructive",
		forward: map[string]string{
			"If-Match": `"trash:t-9:1"`, "Idempotency-Key": "idem-purge",
			"Content-Type": "application/json",
		},
		status: http.StatusNoContent,
	},
}

func TestAgentSitesWriteRoutes(t *testing.T) {
	for _, tc := range agentSiteWriteCases {
		t.Run(tc.name, func(t *testing.T) { assertAgentSiteWrite(t, tc) })
	}
}

// assertAgentSiteWrite checks one table row: request, approval, headers, status.
func assertAgentSiteWrite(t *testing.T, tc siteWriteCase) {
	t.Helper()
	resp := bff.Response{Status: tc.status, ETag: tc.etag}
	if tc.status != http.StatusNoContent {
		resp.Body = []byte(`{"ok":true,"data":{"id":"blog"}}`)
		resp.ContentType = "application/json; charset=utf-8"
	}
	client := &proxyBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	hdr := map[string]string{
		"X-Approval-Token": "browser-jwt", "Cookie": "saopanel_session=secret",
		"Origin": "https://panel.example", "X-Forwarded-For": "203.0.113.5",
	}
	for k, v := range tc.forward {
		hdr[k] = v
	}
	rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, tc.body, hdr)
	if rec.Code != tc.status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != tc.method || client.req.Path != tc.agentPath {
		t.Fatalf("agent request = %s %s, want %s %s",
			client.req.Method, client.req.Path, tc.method, tc.agentPath)
	}
	if client.req.RawQuery != "" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	ap := client.req.Approval
	if ap == nil || ap.NodeID != "n1" || ap.Tool != tc.tool ||
		ap.Risk != tc.risk || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want node n1 tool %q risk %q actor alice",
			ap, tc.tool, tc.risk)
	}
	if string(client.req.BodyBytes) != tc.body {
		t.Fatalf("body bytes = %q, want %q", client.req.BodyBytes, tc.body)
	}
	if client.req.Body != nil {
		t.Fatal("write used Body; the approval hash binds BodyBytes")
	}
	for name, want := range tc.forward {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"X-Approval-Token", "Cookie", "Origin", "X-Forwarded-For"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != tc.etag {
		t.Fatalf("etag = %q, want %q", got, tc.etag)
	}
	if tc.status != http.StatusNoContent && rec.Body.String() != string(resp.Body) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
	}
}

// TestAgentSitesWriteStatusPassthrough keeps a precondition or validation
// failure the agent's own answer: the panel never retries or rewrites it.
func TestAgentSitesWriteStatusPassthrough(t *testing.T) {
	for _, status := range []int{
		http.StatusConflict, http.StatusPreconditionRequired, http.StatusUnprocessableEntity,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			resp := bff.Response{
				Status:      status,
				Body:        []byte(`{"ok":false,"error":{"code":"conflict"}}`),
				ETag:        `"site:blog:2"`,
				ContentType: "application/json; charset=utf-8",
			}
			client := &proxyBFF{resp: resp}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", http.MethodPut, "/api/v1/sites/blog",
				`{"name":"Blog 2"}`, map[string]string{"If-Match": `"site:blog:1"`})
			if rec.Code != status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
			}
			if rec.Body.String() != string(resp.Body) {
				t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
			}
			if got := rec.Header().Get("ETag"); got != resp.ETag {
				t.Fatalf("etag = %q, want %q", got, resp.ETag)
			}
		})
	}
}

func TestAgentSitesWriteAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites",
		`{"id":"blog"}`, map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
}

func TestAgentSitesWriteBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", 4<<20)
		rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites", body,
			map[string]string{"Content-Type": "application/json"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
		}
		if got := len(client.req.BodyBytes); got != len(body) {
			t.Fatalf("forwarded %d bytes, want %d", got, len(body))
		}
	})
	t.Run("one byte over is rejected", func(t *testing.T) {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites",
			strings.Repeat("x", 4<<20+1), map[string]string{"Content-Type": "application/json"})
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "payload_too_large" {
			t.Fatalf("code = %q", code)
		}
		if client.calls != 0 {
			t.Fatalf("bff calls = %d, want 0", client.calls)
		}
	})
}

func TestAgentSitesWriteRejectsOtherPathsAndMethods(t *testing.T) {
	cases := [][2]string{
		{http.MethodPut, "/api/v1/sites"},
		{http.MethodDelete, "/api/v1/sites"},
		{http.MethodPost, "/api/v1/sites/blog"},
		{http.MethodPatch, "/api/v1/sites/blog"},
		{http.MethodPost, "/api/v1/sites/trash"},
		{http.MethodDelete, "/api/v1/sites/trash"},
		{http.MethodPost, "/api/v1/sites/blog/versions/0/restore"},
		{http.MethodPost, "/api/v1/sites/blog/versions/abc/restore"},
		{http.MethodPost, "/api/v1/sites/blog/versions/3"},
		{http.MethodPost, "/api/v1/sites/blog/versions/3/restore/extra"},
		{http.MethodDelete, "/api/v1/sites/blog/versions/3/restore"},
		{http.MethodPost, "/api/nodes/n1/v1/sites/blog/versions/-1/restore"},
	}
	for _, tc := range cases {
		t.Run(tc[0]+" "+tc[1], func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", tc[0], tc[1], `{}`, nil)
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

// TestAgentSiteWriteRouteSegments covers the parser directly, where a router
// may already have cleaned a double slash or a dot segment.
func TestAgentSiteWriteRouteSegments(t *testing.T) {
	for _, tc := range []struct {
		name     string
		method   string
		rest     string
		trailing bool
	}{
		{"trailing slash", http.MethodPost, "", true},
		{"empty segment", http.MethodPost, "blog//versions/3/restore", false},
		{"dot segment", http.MethodPost, "blog/./versions/3/restore", false},
		{"dotdot segment", http.MethodPost, "blog/../versions/3/restore", false},
		{"zero version", http.MethodPost, "blog/versions/0/restore", false},
		{"negative version", http.MethodPost, "blog/versions/-1/restore", false},
		{"non-numeric version", http.MethodPost, "blog/versions/abc/restore", false},
		{"missing restore word", http.MethodPost, "blog/versions/3", false},
		{"trash as site id on put", http.MethodPut, "trash", false},
		{"trash as site id on delete", http.MethodDelete, "trash", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := agentSiteWriteRoute(tc.method, tc.rest, tc.trailing); ok {
				t.Fatalf("%s %q accepted", tc.method, tc.rest)
			}
		})
	}
}
