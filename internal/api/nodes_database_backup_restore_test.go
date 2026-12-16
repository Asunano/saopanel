package api

// P4d-5c: the restore half of the BFF database backup surface. The download
// wire contract is in nodes_database_backup_test.go; these cases pin the
// destructive call, its approval and the guards around the exact route.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// TestAgentDatabaseBackupRestore pins the destructive call: the exact agent
// path, the confirm body byte for byte, the database.restore/destructive
// approval and the agent's 202 answer.
func TestAgentDatabaseBackupRestore(t *testing.T) {
	const (
		body     = `{"confirm":"bk_1"}`
		respBody = `{"ok":true,"data":{"job_id":"job_1"}}`
	)
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusAccepted,
		Body:        []byte(respBody),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/backups/bk_1/restore", body, map[string]string{
			"Content-Type":     "application/json",
			"Idempotency-Key":  "restore-1",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodPost ||
		client.req.Path != "/v1/database/backups/bk_1/restore" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if got := readProxyBody(t, client); got != body {
		t.Fatalf("body bytes = %q, want %q", got, body)
	}
	if got := client.req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "restore-1" {
		t.Fatalf("Idempotency-Key = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "database.restore" ||
		ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want database.restore/destructive n1/alice", ap)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if rec.Body.String() != respBody {
		t.Fatalf("body = %q, want %q", rec.Body.String(), respBody)
	}
}

// TestAgentDatabaseBackupRestoreNodeShape: an explicit node must reach that
// node's agent and bind the approval to it, even with a different home.
func TestAgentDatabaseBackupRestoreNodeShape(t *testing.T) {
	nodes := newProxyNodes()
	nodes.views["n2"] = nodehub.NodeView{ID: "n2", Name: "web-2", Lifecycle: "active"}
	nodes.addrs["n2"] = "http://127.0.0.1:7444"
	client := &proxyBFF{resp: bff.Response{Status: http.StatusAccepted}}
	h := newInventoryHandler(nodes, client)

	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/nodes/n2/v1/database/backups/bk_7/restore?confirm=bk_7",
		`{"confirm":"bk_7"}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if client.addr != "http://127.0.0.1:7444" {
		t.Fatalf("addr = %q, want the explicit node", client.addr)
	}
	if client.req.RawQuery != "confirm=bk_7" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	ap := client.req.Approval
	if ap == nil || ap.NodeID != "n2" ||
		ap.Tool != "database.restore" || ap.Risk != bff.ApprovalRiskDestructive {
		t.Fatalf("approval = %+v", ap)
	}
}

// TestAgentDatabaseBackupRestoreRejects keeps the restore exact: a read, a
// different write method, a deeper path or an invalid id never carries an
// approval.
func TestAgentDatabaseBackupRestoreRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/database/backups/bk_1/restore"},
		{http.MethodPut, "/api/v1/database/backups/bk_1/restore"},
		{http.MethodDelete, "/api/v1/database/backups/bk_1/restore"},
		{http.MethodPost, "/api/v1/database/backups/bk_1/restore/extra"},
		{http.MethodPost, "/api/nodes/n1/v1/database/backups/bk%2F1/restore"},
		{http.MethodPost, "/api/v1/database/backups/%2E%2E/restore"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, `{"confirm":"bk_1"}`, nil)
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

// TestAgentDatabaseBackupRestoreNoHomeNode: a destructive /api/v1 write without
// a home node is refused before the BFF can queue it.
func TestAgentDatabaseBackupRestoreNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &proxyBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/backups/bk_1/restore", `{"confirm":"bk_1"}`, nil)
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

// TestAgentDatabaseBackupRestoreAgentUnauthorized: the agent's 401 is the
// panel's missing node credential, not an expired browser session.
func TestAgentDatabaseBackupRestoreAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusUnauthorized,
		Body:   []byte(`{"ok":false,"error":{"code":"unauthorized"}}`),
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/backups/bk_1/restore", `{"confirm":"bk_1"}`, nil)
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

// TestAgentDatabaseBackupRestoreBodyLimit keeps the restore on the shared 4 MiB
// write bound, so an oversize confirm is a 413 before an approval exists.
func TestAgentDatabaseBackupRestoreBodyLimit(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/backups/bk_1/restore",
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
}
