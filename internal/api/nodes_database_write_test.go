package api

// P4d: the database write surface. The read half and the reads' ETag/304 are
// pinned in nodes_database_test.go; these cases pin the seven mutations: the
// agent path each panel shape maps to, the tool and risk class its approval
// names, the If-Match the agent's precondition reads, and the confirm that
// travels in the body or the query. nodes_database_write_guard_test.go pins
// what the panel refuses before reaching the BFF.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// doDatabaseWrite sends one database mutation as an authenticated principal,
// which is what the approval's actor field is read from, with the browser
// headers a write may carry.
func doDatabaseWrite(t *testing.T, h http.Handler, method, path, body string,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: "alice", Role: "admin"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

const (
	databaseServerBody = `{"name":"pg-main","engine":"postgresql",` +
		`"host":"127.0.0.1","port":5432,"admin_user":"postgres","admin_password":"s3cret"}`
	databaseCreateBody = `{"name":"app","owner":"app"}`
	databaseBackupBody = `{"label":"nightly"}`
)

// agentDatabaseWriteCase is one documented mutation: the panel shape a browser
// sends, the agent route it becomes and the approval the agent checks. Body and
// query travel untouched, so the table pins them too; confirm is deliberately
// present in the body of one destructive case and in the query of its twin.
type agentDatabaseWriteCase struct {
	name, method, path, body string
	wantPath, wantQuery      string
	ifMatch                  string
	tool, risk               string
	status                   int
	respBody, etag           string
}

var agentDatabaseWriteCases = []agentDatabaseWriteCase{
	{
		name: "server create (home)", method: http.MethodPost,
		path: "/api/v1/database/servers", body: databaseServerBody,
		wantPath: "/v1/database/servers", tool: "database.write", risk: bff.ApprovalRiskWrite,
		status: http.StatusCreated, etag: `"dbserver:pg-main:1"`,
		respBody: `{"ok":true,"data":{"id":"pg-main","version":1}}`,
	},
	{
		name: "server create (explicit node)", method: http.MethodPost,
		path: "/api/nodes/n1/v1/database/servers", body: databaseServerBody,
		wantPath: "/v1/database/servers", tool: "database.write", risk: bff.ApprovalRiskWrite,
		status: http.StatusCreated, etag: `"dbserver:pg-main:1"`,
		respBody: `{"ok":true,"data":{"id":"pg-main","version":1}}`,
	},
	{
		name: "server update", method: http.MethodPut,
		path: "/api/v1/database/servers/pg-main", body: `{"port":5433}`,
		wantPath: "/v1/database/servers/pg-main", ifMatch: `"dbserver:pg-main:1"`,
		tool: "database.write", risk: bff.ApprovalRiskWrite, status: http.StatusOK,
		etag: `"dbserver:pg-main:2"`, respBody: `{"ok":true,"data":{"id":"pg-main","version":2}}`,
	},
	{
		name: "server update (explicit node)", method: http.MethodPut,
		path: "/api/nodes/n1/v1/database/servers/pg-main", body: `{"port":5433}`,
		wantPath: "/v1/database/servers/pg-main", ifMatch: `"dbserver:pg-main:1"`,
		tool: "database.write", risk: bff.ApprovalRiskWrite, status: http.StatusOK,
		etag: `"dbserver:pg-main:2"`, respBody: `{"ok":true,"data":{"id":"pg-main","version":2}}`,
	},
	{
		name: "server delete with body confirm", method: http.MethodDelete,
		path: "/api/v1/database/servers/pg-main", body: `{"confirm":"pg-main"}`,
		wantPath: "/v1/database/servers/pg-main", ifMatch: `"dbserver:pg-main:2"`,
		tool: "database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "server delete with query confirm", method: http.MethodDelete,
		path:     "/api/nodes/n1/v1/database/servers/pg-main?confirm=pg-main",
		wantPath: "/v1/database/servers/pg-main", wantQuery: "confirm=pg-main",
		ifMatch: `"dbserver:pg-main:2"`,
		tool:    "database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "database create", method: http.MethodPost,
		path: "/api/v1/database/servers/pg-main/databases", body: databaseCreateBody,
		wantPath: "/v1/database/servers/pg-main/databases", ifMatch: `"dbserver:pg-main:2"`,
		tool: "database.write", risk: bff.ApprovalRiskWrite, status: http.StatusCreated,
		etag: `"db:app:1"`, respBody: `{"ok":true,"data":{"id":"app","version":1}}`,
	},
	{
		name: "database delete with body confirm", method: http.MethodDelete,
		path: "/api/v1/database/databases/app", body: `{"confirm":"app"}`,
		wantPath: "/v1/database/databases/app", ifMatch: `"db:app:1"`,
		tool: "database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "database delete with query confirm", method: http.MethodDelete,
		path:     "/api/nodes/n1/v1/database/databases/app?confirm=app",
		wantPath: "/v1/database/databases/app", wantQuery: "confirm=app",
		ifMatch: `"db:app:1"`,
		tool:    "database.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "backup create", method: http.MethodPost,
		path: "/api/v1/database/databases/app/backups", body: databaseBackupBody,
		wantPath: "/v1/database/databases/app/backups", ifMatch: `"db:app:1"`,
		tool: "database.backup", risk: bff.ApprovalRiskWrite, status: http.StatusAccepted,
		respBody: `{"ok":true,"data":{"job_id":"job_1"}}`,
	},
	{
		name: "backup create (explicit node)", method: http.MethodPost,
		path: "/api/nodes/n1/v1/database/databases/app/backups", body: databaseBackupBody,
		wantPath: "/v1/database/databases/app/backups", ifMatch: `"db:app:1"`,
		tool: "database.backup", risk: bff.ApprovalRiskWrite, status: http.StatusAccepted,
		respBody: `{"ok":true,"data":{"job_id":"job_1"}}`,
	},
	{
		name: "backup delete with body confirm", method: http.MethodDelete,
		path: "/api/v1/database/backups/bk_1", body: `{"confirm":"bk_1"}`,
		wantPath: "/v1/database/backups/bk_1",
		tool:     "database.backup.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "backup delete with query confirm", method: http.MethodDelete,
		path:     "/api/nodes/n1/v1/database/backups/bk_1?confirm=bk_1",
		wantPath: "/v1/database/backups/bk_1", wantQuery: "confirm=bk_1",
		tool: "database.backup.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "schema export", method: http.MethodPost,
		path: "/api/v1/database/databases/app/export", body: `{}`,
		wantPath: "/v1/database/databases/app/export",
		tool:     "database.export", risk: bff.ApprovalRiskWrite, status: http.StatusAccepted,
		respBody: `{"ok":true,"data":{"job_id":"job_1","backup_id":"bk_1"}}`,
	},
	{
		name: "instance export (explicit node)", method: http.MethodPost,
		path: "/api/nodes/n1/v1/database/servers/pg-main/export", body: `{"name":"nightly"}`,
		wantPath: "/v1/database/servers/pg-main/export",
		tool:     "database.export", risk: bff.ApprovalRiskWrite, status: http.StatusAccepted,
		respBody: `{"ok":true,"data":{"job_id":"job_1","backup_id":"bk_1"}}`,
	},
	{
		name: "uploaded import", method: http.MethodPost,
		path:     "/api/v1/database/databases/app/import",
		body:     `{"path":"/opt/saopanel/state/backups/database/imports/x.sql","confirm":"app"}`,
		wantPath: "/v1/database/databases/app/import",
		tool:     "database.import", risk: bff.ApprovalRiskDestructive,
		status: http.StatusAccepted, respBody: `{"ok":true,"data":{"job_id":"job_1"}}`,
	},
}

// TestAgentDatabaseWrites pins the seven mutations in both address shapes: the
// agent path, the method, the untouched body and query, the If-Match the
// agent's precondition reads, the approval's tool/risk/actor, and the response
// the panel copies back.
func TestAgentDatabaseWrites(t *testing.T) {
	for _, tc := range agentDatabaseWriteCases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      tc.status,
				Body:        []byte(tc.respBody),
				ETag:        tc.etag,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			hdr := map[string]string{
				"Content-Type":     "application/json",
				"X-Approval-Token": "browser-token",
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
			}
			if tc.ifMatch != "" {
				hdr["If-Match"] = tc.ifMatch
			}
			rec := doDatabaseWrite(t, h, tc.method, tc.path, tc.body, hdr)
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
			if got := readProxyBody(t, client); got != tc.body {
				t.Fatalf("body bytes = %q, want %q", got, tc.body)
			}
			if got := client.req.Header.Get("If-Match"); got != tc.ifMatch {
				t.Fatalf("If-Match forwarded = %q, want %q", got, tc.ifMatch)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != tc.risk ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v, want tool %q risk %q n1/alice", ap, tc.tool, tc.risk)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if got := rec.Header().Get("ETag"); got != tc.etag {
				t.Fatalf("etag = %q, want %q", got, tc.etag)
			}
			if rec.Body.String() != tc.respBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.respBody)
			}
		})
	}
}

// TestAgentDatabaseWriteHeaders keeps the write path on the same whitelist as
// the reads: the panel's cookie and origin never cross to the agent, while the
// JSON Content-Type and the Idempotency-Key do.
func TestAgentDatabaseWriteHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doDatabaseWrite(t, h, http.MethodPost, "/api/v1/database/servers", databaseServerBody,
		map[string]string{
			"Content-Type":     "application/json",
			"Idempotency-Key":  "db-create-1",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": "db-create-1",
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

// TestAgentDatabaseWriteNodeShape: a write addressed to an explicit node must
// reach that node's agent even when the session has a different home.
func TestAgentDatabaseWriteNodeShape(t *testing.T) {
	nodes := newProxyNodes()
	nodes.views["n2"] = nodehub.NodeView{ID: "n2", Name: "web-2", Lifecycle: "active"}
	nodes.addrs["n2"] = "http://127.0.0.1:7444"
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNoContent}}
	h := newInventoryHandler(nodes, client)

	rec := doDatabaseWrite(t, h, http.MethodDelete, "/api/nodes/n2/v1/database/backups/bk_1",
		`{"confirm":"bk_1"}`, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body.String())
	}
	if client.addr != "http://127.0.0.1:7444" {
		t.Fatalf("addr = %q, want the explicit node", client.addr)
	}
	if client.req.Path != "/v1/database/backups/bk_1" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if ap := client.req.Approval; ap == nil || ap.NodeID != "n2" ||
		ap.Tool != "database.backup.delete" || ap.Risk != bff.ApprovalRiskDestructive {
		t.Fatalf("approval = %+v", ap)
	}
}
