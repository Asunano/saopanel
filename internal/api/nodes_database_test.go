package api

// P4d: the read-only half of the database-registry proxy. The agent owns the
// server, database and backup rows and their ETags; the panel resolves the node
// and forwards the read without deriving a validator of its own. Every path
// under the domain is forwarded, so a nested resource the panel does not model
// still reaches the agent instead of becoming a panel 404. The seven mutations
// live in nodes_database_write.go with their own exact-route table.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// agentDatabaseReadCases covers both address shapes for servers, databases and
// backups, including the nested collections and a deeper path the panel does
// not parse itself.
var agentDatabaseReadCases = []struct{ path, wantPath, wantQuery, etag string }{
	{"/api/v1/database/servers", "/v1/database/servers", "", ""},
	{"/api/nodes/n1/v1/database/servers", "/v1/database/servers", "", ""},
	{"/api/v1/database/servers?engine=postgresql", "/v1/database/servers", "engine=postgresql", ""},
	{"/api/v1/database/servers/pg-main", "/v1/database/servers/pg-main", "", `"dbserver:pg-main:3"`},
	{"/api/nodes/n1/v1/database/servers/pg-main", "/v1/database/servers/pg-main", "", `"dbserver:pg-main:3"`},
	{"/api/v1/database/servers/pg-main/databases", "/v1/database/servers/pg-main/databases", "", ""},
	{"/api/nodes/n1/v1/database/servers/pg-main/databases", "/v1/database/servers/pg-main/databases", "", ""},
	{"/api/v1/database/databases/app", "/v1/database/databases/app", "", `"db:app:5"`},
	{"/api/nodes/n1/v1/database/databases/app", "/v1/database/databases/app", "", `"db:app:5"`},
	{"/api/v1/database/databases/app/backups?limit=20", "/v1/database/databases/app/backups", "limit=20", ""},
	{"/api/nodes/n1/v1/database/databases/app/backups", "/v1/database/databases/app/backups", "", ""},
	{"/api/v1/database/backups/bk_1", "/v1/database/backups/bk_1", "", ""},
	{"/api/nodes/n1/v1/database/backups/bk_1", "/v1/database/backups/bk_1", "", ""},
	{
		"/api/v1/database/servers/pg-main/databases/app/backups?limit=5",
		"/v1/database/servers/pg-main/databases/app/backups", "limit=5", "",
	},
}

// TestAgentDatabaseReadShapes pins those paths. The agent's ETag is copied
// when it sends one; a list has no validator.
func TestAgentDatabaseReadShapes(t *testing.T) {
	const (
		body        = `{"ok":true,"data":{"items":[]}}`
		ifNoneMatch = `"db:app:4"`
	)
	for _, tc := range agentDatabaseReadCases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(body),
				ETag:        tc.etag,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"If-None-Match":    ifNoneMatch,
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
			if client.req.Method != http.MethodGet {
				t.Fatalf("method = %q", client.req.Method)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if got := client.req.Header.Get("If-None-Match"); got != ifNoneMatch {
				t.Fatalf("If-None-Match forwarded = %q", got)
			}
			if client.req.Approval != nil {
				t.Fatalf("read carried approval %+v", client.req.Approval)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("read forwarded the browser approval header: %q", got)
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			if got := rec.Header().Get("ETag"); got != tc.etag {
				t.Fatalf("etag = %q, want %q", got, tc.etag)
			}
			if rec.Body.String() != body {
				t.Fatalf("body = %q", rec.Body.String())
			}
		})
	}
}

// TestAgentDatabaseReadNotModified keeps the agent's 304 bodyless and its
// validator intact; the panel neither reads the registry nor invents a body.
func TestAgentDatabaseReadNotModified(t *testing.T) {
	const etag = `"db:app:5"`
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNotModified, ETag: etag}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/database/databases/app",
		map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != etag {
		t.Fatalf("etag = %q", got)
	}
	if got := client.req.Header.Get("If-None-Match"); got != etag {
		t.Fatalf("If-None-Match forwarded = %q", got)
	}
}

// TestAgentDatabaseRejectsWrites is the exact-route guard: a method or path the
// write table does not name must never become a buffered read or an approval
// for a different action. The seven documented mutations are pinned in
// nodes_database_write_test.go.
func TestAgentDatabaseRejectsWrites(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/database"},
		{http.MethodPost, "/api/v1/database/users"},
		{http.MethodDelete, "/api/v1/database/servers"},
		{http.MethodPost, "/api/v1/database/servers/pg-main"},
		{http.MethodPatch, "/api/nodes/n1/v1/database/servers/pg-main"},
		{http.MethodPut, "/api/v1/database/databases/app"},
		{http.MethodPost, "/api/v1/database/backups/bk_1"},
		{http.MethodDelete, "/api/v1/database/databases/app/backups/bk_1"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, tc.method, tc.path, nil)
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

// TestAgentDatabaseNoHomeNode keeps every /api/v1 shape fail-closed: without a
// home node the panel cannot know which node's registry is meant, so it answers
// 409 before reaching the BFF.
func TestAgentDatabaseNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	for _, path := range []string{
		"/api/v1/database/servers",
		"/api/v1/database/servers/pg-main/databases",
		"/api/v1/database/databases/app/backups",
		"/api/v1/database/backups/bk_1",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doProxy(t, h, http.MethodGet, path, nil)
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

// TestAgentDatabaseCredentialRejected keeps the agent's 401 from looking like
// the browser session expired: the panel's node credential is the broken part.
func TestAgentDatabaseCredentialRejected(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusUnauthorized,
		Body:   []byte(`{"ok":false,"error":{"code":"unauthorized"}}`),
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/servers", nil)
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
