package api

// P4d-6: the BFF site-database binding surface. The read half is the generic
// agent read proxy; these cases pin that GET stays a read, and the two writes:
// the agent path each panel shape maps to, the untouched body and query, the
// approval tool/risk, the panel's own 201 Location, and the guards the panel
// applies before reaching the BFF.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

const (
	siteDatabaseBindBody = `{"database_id":"app","server_id":"pg-main","purpose":"site data"}`
	siteDatabaseListBody = `{"ok":true,"data":{"items":[{"site_id":"blog",` +
		`"database_id":"app","server_id":"pg-main","purpose":"site data"}]}}`
)

// TestAgentSiteDatabaseRead keeps GET /sites/{id}/databases on the generic read
// proxy in both address shapes: the agent path is rebuilt, the ETag and body
// are the agent's, and browser credentials never cross inward.
func TestAgentSiteDatabaseRead(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"home", "/api/v1/sites/blog/databases"},
		{"explicit node", "/api/nodes/n1/v1/sites/blog/databases"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(siteDatabaseListBody),
				ETag:        `"site-databases:blog:2"`,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"If-None-Match": `"site-databases:blog:1"`,
				"Accept":        "application/json",
				"Cookie":        "saopanel_session=secret",
				"Origin":        "https://panel.example",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
				t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
			}
			if client.req.Method != http.MethodGet ||
				client.req.Path != "/v1/sites/blog/databases" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := client.req.Header.Get("If-None-Match"); got != `"site-databases:blog:1"` {
				t.Fatalf("if-none-match = %q", got)
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			if got := rec.Header().Get("ETag"); got != `"site-databases:blog:2"` {
				t.Fatalf("etag = %q", got)
			}
			if rec.Body.String() != siteDatabaseListBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), siteDatabaseListBody)
			}
		})
	}
}

// TestAgentSiteDatabaseReadNoHomeNode keeps the read half fail-closed too: a
// /api/v1 path without a home node is 409 before the BFF is called.
func TestAgentSiteDatabaseReadNoHomeNode(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(proxyNodes{inventoryTestNodes: newInventoryNode()}, client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/sites/blog/databases", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// siteDatabaseWriteCase is one documented binding mutation: the panel shape a
// browser sends, the agent route it becomes, and the approval the agent checks.
type siteDatabaseWriteCase struct {
	name, method, path, body string
	wantPath, wantQuery      string
	wantLocation             string
	tool, risk               string
	status                   int
	respBody                 string
}

var siteDatabaseWriteCases = []siteDatabaseWriteCase{
	{
		name: "bind (home)", method: http.MethodPost,
		path: "/api/v1/sites/blog/databases", body: siteDatabaseBindBody,
		wantPath:     "/v1/sites/blog/databases",
		wantLocation: "/api/v1/sites/blog/databases/app",
		tool:         "sites.database", risk: bff.ApprovalRiskWrite,
		status:   http.StatusCreated,
		respBody: `{"ok":true,"data":{"site_id":"blog","database_id":"app","server_id":"pg-main"}}`,
	},
	{
		name: "bind (explicit node)", method: http.MethodPost,
		path: "/api/nodes/n1/v1/sites/blog/databases", body: siteDatabaseBindBody,
		wantPath:     "/v1/sites/blog/databases",
		wantLocation: "/api/nodes/n1/v1/sites/blog/databases/app",
		tool:         "sites.database", risk: bff.ApprovalRiskWrite,
		status:   http.StatusCreated,
		respBody: `{"ok":true,"data":{"site_id":"blog","database_id":"app","server_id":"pg-main"}}`,
	},
	{
		name: "bind keeps a colon in the location", method: http.MethodPost,
		path: "/api/v1/sites/blog/databases", body: siteDatabaseBindBody,
		wantPath:     "/v1/sites/blog/databases",
		wantLocation: "/api/v1/sites/blog/databases/app:main",
		tool:         "sites.database", risk: bff.ApprovalRiskWrite,
		status:   http.StatusCreated,
		respBody: `{"ok":true,"data":{"site_id":"blog","database_id":"app:main"}}`,
	},
	{
		name: "unbind (home)", method: http.MethodDelete,
		path:     "/api/v1/sites/blog/databases/app?confirm=app",
		wantPath: "/v1/sites/blog/databases/app", wantQuery: "confirm=app",
		tool: "sites.database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "unbind decodes an escaped colon", method: http.MethodDelete,
		path:     "/api/nodes/n1/v1/sites/blog/databases/app%3A1?confirm=app%3A1",
		wantPath: "/v1/sites/blog/databases/app:1", wantQuery: "confirm=app%3A1",
		tool: "sites.database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
}

// TestAgentSiteDatabaseWrites pins the two mutations: the agent path, method,
// untouched body and query, the approval's tool/risk/actor, the panel's own 201
// Location and the response the panel copies back.
func TestAgentSiteDatabaseWrites(t *testing.T) {
	for _, tc := range siteDatabaseWriteCases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      tc.status,
				Body:        []byte(tc.respBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, tc.body,
				map[string]string{"Content-Type": "application/json"})
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if client.calls != 1 || client.req.Method != tc.method {
				t.Fatalf("request = %s calls = %d", client.req.Method, client.calls)
			}
			if client.req.Path != tc.wantPath {
				t.Fatalf("agent path = %q, want %q", client.req.Path, tc.wantPath)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if string(client.req.BodyBytes) != tc.body || client.req.Body != nil {
				t.Fatalf("body bytes = %q body = %v", client.req.BodyBytes, client.req.Body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != tc.risk ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v, want tool %q risk %q n1/alice", ap, tc.tool, tc.risk)
			}
			if got := rec.Header().Get("Location"); got != tc.wantLocation {
				t.Fatalf("location = %q, want %q", got, tc.wantLocation)
			}
			if rec.Body.String() != tc.respBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.respBody)
			}
		})
	}
}

// TestAgentSiteDatabaseWriteHeaders keeps the write path on the write
// whitelist: JSON, validators and the idempotency key cross, while the panel's
// cookie, origin and the browser's own approval token never do.
func TestAgentSiteDatabaseWriteHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusCreated,
		Body:        []byte(`{"ok":true,"data":{"database_id":"app"}}`),
		ContentType: "application/json",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites/blog/databases",
		siteDatabaseBindBody, map[string]string{
			"Content-Type":     "application/json",
			"Idempotency-Key":  "bind-1",
			"If-Match":         `"site:blog:3"`,
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": "bind-1",
		"If-Match": `"site:blog:3"`,
	} {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
}

// TestAgentSiteDatabaseWriteRejects is the exact-route guard: an unknown
// method, shape or id must never become a buffered read or an approval.
func TestAgentSiteDatabaseWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/sites/blog/databases/app"},
		{http.MethodDelete, "/api/v1/sites/blog/databases"},
		{http.MethodPut, "/api/v1/sites/blog/databases"},
		{http.MethodPatch, "/api/v1/sites/blog/databases"},
		{http.MethodDelete, "/api/v1/sites/blog/databases/app/extra"},
		{http.MethodPost, "/api/v1/sites/blog/databases/"},
		{http.MethodDelete, "/api/v1/sites/blog/databases/"},
		{http.MethodPost, "/api/v1/sites/blog/databases/%2E%2E"},
		{http.MethodDelete, "/api/v1/sites/blog/databases/%2E%2E"},
		{http.MethodDelete, "/api/v1/sites/blog/databases/%2E"},
		{http.MethodPost, "/api/v1/sites/blog/databases/app%2Fother"},
		{http.MethodDelete, "/api/v1/sites/blog/databases/app%2Fother"},
		{http.MethodPost, "/api/v1/sites/trash/databases"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, `{}`, nil)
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

// TestAgentSiteDatabaseWriteNoHomeNode keeps /api/v1 writes fail-closed: without
// a home node the panel answers 409 before reaching the BFF.
func TestAgentSiteDatabaseWriteNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/sites/blog/databases", siteDatabaseBindBody},
		{http.MethodDelete, "/api/v1/sites/blog/databases/app?confirm=app", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, tc.body, nil)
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

// TestAgentSiteDatabaseWriteAgentUnauthorized: the agent's 401 is the panel's
// missing node credential, not an expired browser session, so it surfaces as
// 503 for both binding writes.
func TestAgentSiteDatabaseWriteAgentUnauthorized(t *testing.T) {
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/sites/blog/databases", siteDatabaseBindBody},
		{http.MethodDelete, "/api/v1/sites/blog/databases/app?confirm=app", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: http.StatusUnauthorized,
				Body:   []byte(`{"ok":false,"error":{"code":"unauthorized"}}`),
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, tc.body, nil)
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

// TestAgentSiteDatabaseWriteBodyLimit keeps both writes on the 4 MiB bound:
// exactly 4 MiB is forwarded byte for byte, one byte over is a 413 here.
func TestAgentSiteDatabaseWriteBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", agentWriteBodyMax)
		rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites/blog/databases",
			body, nil)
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
		rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites/blog/databases",
			strings.Repeat("x", agentWriteBodyMax+1), nil)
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
