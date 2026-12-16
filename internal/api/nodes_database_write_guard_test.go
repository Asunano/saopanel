package api

// P4d: the guards of the database write surface. The seven documented mutations
// and their approvals are pinned in nodes_database_write_test.go; these cases
// pin what the panel refuses before reaching the BFF — an unknown method, path,
// collection or action word (405), a missing home node (409), the agent's
// rejected credential (503), an oversize body (413) — and the one-segment id
// rule the path builder applies.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentDatabaseWriteRejects is the exact-route guard: an unknown method,
// path, collection or action word must never become a buffered read or an
// approval for a different route.
func TestAgentDatabaseWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/database"},
		{http.MethodPost, "/api/v1/database/users"},
		{http.MethodDelete, "/api/v1/database/servers"},
		{http.MethodPut, "/api/nodes/n1/v1/database/servers"},
		{http.MethodPost, "/api/v1/database/servers/pg-main"},
		{http.MethodPut, "/api/v1/database/servers/pg-main/databases"},
		{http.MethodPost, "/api/v1/database/servers/pg-main/databases/app"},
		{http.MethodPost, "/api/v1/database/servers/pg-main/databases/app/backups"},
		{http.MethodDelete, "/api/v1/database/databases"},
		{http.MethodPost, "/api/v1/database/databases/app"},
		{http.MethodDelete, "/api/v1/database/databases/app/backups"},
		{http.MethodPost, "/api/v1/database/databases/app/backups/bk_1"},
		{http.MethodDelete, "/api/v1/database/backups"},
		{http.MethodPut, "/api/v1/database/backups/bk_1"},
		{http.MethodPost, "/api/v1/database/backups/bk_1"},
		{http.MethodPost, "/api/v1/database/servers/pg-main/databases/"},
		{http.MethodPost, "/api/v1/database/servers//databases"},
		{http.MethodPut, "/api/v1/database/servers/%2E%2E"},
		{http.MethodPut, "/api/v1/database/servers/%2E"},
		{http.MethodPut, "/api/v1/database/servers/../databases"},
		{http.MethodDelete, "/api/v1/database/servers/pg%2Fmain"},
		{http.MethodDelete, "/api/v1/database/databases/app%2Fother"},
		{http.MethodDelete, "/api/v1/database/backups/bk%2F1"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, "", nil)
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

// TestAgentDatabaseWriteNoHomeNode keeps every /api/v1 write fail-closed:
// without a home node the panel cannot know which node's registry is meant, so
// it answers 409 before reaching the BFF.
func TestAgentDatabaseWriteNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/database/servers", databaseServerBody},
		{http.MethodPut, "/api/v1/database/servers/pg-main", `{"port":5433}`},
		{http.MethodDelete, "/api/v1/database/servers/pg-main", `{"confirm":"pg-main"}`},
		{http.MethodPost, "/api/v1/database/servers/pg-main/databases", databaseCreateBody},
		{http.MethodDelete, "/api/v1/database/databases/app", `{"confirm":"app"}`},
		{http.MethodPost, "/api/v1/database/databases/app/backups", databaseBackupBody},
		{http.MethodDelete, "/api/v1/database/backups/bk_1", `{"confirm":"bk_1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, tc.body, nil)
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

// TestAgentDatabaseWriteAgentUnauthorized: the agent's 401 is the panel's
// missing node credential, not an expired browser session, so it surfaces as
// 503 for each kind of write.
func TestAgentDatabaseWriteAgentUnauthorized(t *testing.T) {
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/database/servers", databaseServerBody},
		{http.MethodPut, "/api/v1/database/servers/pg-main", `{"port":5433}`},
		{http.MethodDelete, "/api/v1/database/backups/bk_1", `{"confirm":"bk_1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: http.StatusUnauthorized,
				Body:   []byte(`{"ok":false,"error":{"code":"unauthorized"}}`),
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, tc.body, nil)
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

// TestAgentDatabaseWriteBodyLimit keeps every write on the same 4 MiB bound:
// exactly 4 MiB is forwarded byte for byte, one byte over is a 413 here rather
// than an approval the agent would have to reject.
func TestAgentDatabaseWriteBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", agentWriteBodyMax)
		rec := doDatabaseWrite(t, h, http.MethodPost, "/api/v1/database/servers", body, nil)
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
		rec := doDatabaseWrite(t, h, http.MethodPost, "/api/v1/database/servers",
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

// TestAgentDatabaseID covers the one-segment rule directly: a percent-escaped
// slash is not an id, and a dot segment is refused even when it arrived
// escaped.
func TestAgentDatabaseID(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		want    string
		ok      bool
	}{
		{"pg-main", false, "pg-main", true},
		{"pg%2Dmain", true, "pg-main", true},
		{"app_1.2", false, "app_1.2", true},
		{"a b", false, "a b", true}, // the agent's own id rule decides
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"pg%2Fmain", true, "", false},
		{`pg\main`, false, "", false},
		{"app?x=1", false, "", false},
		{"app#x", false, "", false},
		{"%", false, "%", true},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			got, ok := agentDatabaseID(tc.segment, tc.escaped)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("agentDatabaseID(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, got, ok, tc.want, tc.ok)
			}
		})
	}
}
