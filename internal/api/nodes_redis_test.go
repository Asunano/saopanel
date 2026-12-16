package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentRedisReadShapes pins both address shapes and the key segment
// decoding. The agent owns the keyspace, so the panel forwards the read rather
// than listing anything itself.
func TestAgentRedisReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/redis/status", "/v1/redis/status", ""},
		{"/api/nodes/n1/v1/redis/status", "/v1/redis/status", ""},
		{"/api/v1/redis/keys?match=user:*&cursor=17", "/v1/redis/keys", "match=user:*&cursor=17"},
		{"/api/nodes/n1/v1/redis/keys?match=*", "/v1/redis/keys", "match=*"},
		// chi returns the explicitly escaped path when RawPath is set; the
		// panel decodes the key once so the BFF does not escape it twice.
		{"/api/v1/redis/keys/user%3A1", "/v1/redis/keys/user:1", ""},
		{"/api/v1/redis/keys/user%20name", "/v1/redis/keys/user name", ""},
		{"/api/v1/redis/keys/100%252F", "/v1/redis/keys/100%2F", ""},
		{"/api/v1/redis/connections?conn=c1", "/v1/redis/connections", "conn=c1"},
		{"/api/nodes/n1/v1/redis/connections", "/v1/redis/connections", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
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
		})
	}
}

// TestAgentRedisInvalidMethodsRejected pins the exact write table: a method
// or shape the agent does not serve is a 405 from the panel before any BFF
// call, never a buffered read or an approval minted for the wrong tool.
func TestAgentRedisInvalidMethodsRejected(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/redis/status"},
		{http.MethodPatch, "/api/v1/redis/keys"},
		{http.MethodDelete, "/api/v1/redis/keys"},
		{http.MethodDelete, "/api/v1/redis/keys/user:1?confirm=user:1"},
		{http.MethodPut, "/api/v1/redis/keys/user:1"},
		{http.MethodDelete, "/api/v1/redis/keys/delete"},
		{http.MethodPut, "/api/v1/redis/keys/expire"},
		{http.MethodGet, "/api/v1/redis/flush"},
		{http.MethodDelete, "/api/v1/redis/backups"},
		{http.MethodGet, "/api/v1/redis/backups/redis-20260101-000000.rdb"},
		{http.MethodPost, "/api/nodes/n1/v1/redis/backups/redis-20260101-000000.rdb"},
		{http.MethodPost, "/api/nodes/n1/v1/redis/backups/redis-20260101-000000.rdb/download"},
		{http.MethodDelete, "/api/v1/redis/keys/"},
		{http.MethodDelete, "/api/v1/redis/keys//user:1"},
		{http.MethodPost, "/api/v1/redis"},
		{http.MethodPost, "/api/v1/redis/backups/redis-20260101-000000.rdb/download/extra"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc.method, tc.path, "", nil)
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

// TestAgentRedisKeyParsing covers the one-segment rule directly. A percent-
// escaped slash is part of the key, not a path separator; a decoded dot
// segment is refused even when it arrived escaped.
func TestAgentRedisKeyParsing(t *testing.T) {
	cases := []struct {
		rest    string
		escaped bool
		key     string
		ok      bool
	}{
		{"keys/user:1", false, "user:1", true},
		{"keys/user%3A1", true, "user:1", true},
		{"keys/user name", false, "user name", true},
		{"keys/100%2F", false, "100%2F", true},
		{"keys/a%2Fb", true, "a/b", true},
		{"keys/a/b", false, "", false},
		{"keys/", false, "", false},
		{"keys/.", false, "", false},
		{"keys/%2E%2E", true, "", false},
		{"keys/a%2F..", true, "", false},
		{"status", false, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.rest, func(t *testing.T) {
			key, ok := agentRedisKey(tc.rest, tc.escaped)
			if ok != tc.ok || key != tc.key {
				t.Fatalf("agentRedisKey(%q, %v) = %q, %v; want %q, %v",
					tc.rest, tc.escaped, key, ok, tc.key, tc.ok)
			}
		})
	}
}

// TestAgentRedisNoHomeNode keeps the /api/v1 shape fail-closed: without a home
// node the panel cannot know which node's Redis is meant, so it answers 409
// before reaching the BFF. Only reads exist now, so only reads are listed.
func TestAgentRedisNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ path string }{
		{"/api/v1/redis/status"},
		{"/api/v1/redis/keys?match=*"},
		{"/api/v1/redis/keys/user%3A1"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doProxy(t, h, http.MethodGet, tc.path, nil)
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
