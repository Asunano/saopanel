package api

// P4d-4: the account write surface. The routes are user-scoped because the
// agent's grammar is servers/{id}/users[/{user}[/grants|/password]], and the
// agent's confirm dispatch reads the user from that same path; these cases pin
// the agent path and query each panel shape maps to, the tool/risk class its
// approval names, the untouched body and confirm, and what the panel refuses
// before reaching the BFF (405, 409, 413, 503).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

const (
	databaseUserCreateBody = `{"user":"app","host":"%","password":"s3cret"}`
	databaseUserGrantBody  = `{"database":"app","privileges":["SELECT","INSERT"]}`
	databaseUserRevokeBody = `{"database":"app","confirm":"app@app"}`
	databaseUserPassword   = `{"password":"n3w-s3cret","confirm":"app"}`
)

// agentDatabaseAccountCase is one documented account mutation: the panel shape a
// browser sends, the agent route it becomes, the approval the agent checks and
// the answer the panel copies back. Body and query travel untouched, so the
// table pins them too; one destructive route is present with a body confirm and
// its twin with a query confirm.
type agentDatabaseAccountCase struct {
	name, method, path, body string
	wantPath, wantQuery      string
	tool, risk               string
	status                   int
	respBody, etag           string
}

var agentDatabaseAccountCases = []agentDatabaseAccountCase{
	{
		name: "account create", method: http.MethodPost,
		path: "/api/v1/database/servers/db-main/users", body: databaseUserCreateBody,
		wantPath: "/v1/database/servers/db-main/users",
		tool:     "database.user", risk: bff.ApprovalRiskWrite, status: http.StatusCreated,
		etag:     `"dbuser:db-main:app:1"`,
		respBody: `{"ok":true,"data":{"user":"app","host":"%"}}`,
	},
	{
		name: "account create (explicit node)", method: http.MethodPost,
		path: "/api/nodes/n1/v1/database/servers/db-main/users", body: databaseUserCreateBody,
		wantPath: "/v1/database/servers/db-main/users",
		tool:     "database.user", risk: bff.ApprovalRiskWrite, status: http.StatusCreated,
		respBody: `{"ok":true,"data":{"user":"app","host":"%"}}`,
	},
	{
		name: "account delete with query confirm", method: http.MethodDelete,
		path:      "/api/v1/database/servers/db-main/users/app?host=%25&confirm=app",
		wantPath:  "/v1/database/servers/db-main/users/app",
		wantQuery: "host=%25&confirm=app",
		tool:      "database.user.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "account delete with body confirm", method: http.MethodDelete,
		path: "/api/nodes/n1/v1/database/servers/db-main/users/app", body: `{"confirm":"app"}`,
		wantPath: "/v1/database/servers/db-main/users/app",
		tool:     "database.user.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "grant apply", method: http.MethodPost,
		path:     "/api/nodes/n1/v1/database/servers/db-main/users/app/grants",
		body:     databaseUserGrantBody,
		wantPath: "/v1/database/servers/db-main/users/app/grants",
		tool:     "database.grant", risk: bff.ApprovalRiskWrite, status: http.StatusOK,
		respBody: `{"ok":true,"data":{"user":"app","database":"app"}}`,
	},
	{
		name: "grant revoke with body confirm", method: http.MethodDelete,
		path: "/api/v1/database/servers/db-main/users/app/grants", body: databaseUserRevokeBody,
		wantPath: "/v1/database/servers/db-main/users/app/grants",
		tool:     "database.grant.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "grant revoke with query confirm", method: http.MethodDelete,
		path:      "/api/nodes/n1/v1/database/servers/db-main/users/app/grants?confirm=app%40app",
		body:      databaseUserRevokeBody,
		wantPath:  "/v1/database/servers/db-main/users/app/grants",
		wantQuery: "confirm=app%40app",
		tool:      "database.grant.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "password change", method: http.MethodPut,
		path:     "/api/v1/database/servers/db-main/users/app/password",
		body:     databaseUserPassword,
		wantPath: "/v1/database/servers/db-main/users/app/password",
		tool:     "database.password", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "password change (explicit node)", method: http.MethodPut,
		path:     "/api/nodes/n1/v1/database/servers/db-main/users/app/password",
		body:     databaseUserPassword,
		wantPath: "/v1/database/servers/db-main/users/app/password",
		tool:     "database.password", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		name: "root password reset", method: http.MethodPost,
		path:     "/api/v1/database/servers/db-main/root-password",
		body:     `{"password":"root-s3cret","confirm":"root"}`,
		wantPath: "/v1/database/servers/db-main/root-password",
		tool:     "database.password", risk: bff.ApprovalRiskDestructive, status: http.StatusOK,
		respBody: `{"ok":true,"data":{"account":"root","host":"localhost","dsn_updated":false}}`,
	},
	{
		// A colon is a legal id and account character, so it must survive the
		// wildcard instead of being read as a second segment.
		name: "colon in id and account", method: http.MethodDelete,
		path:      "/api/v1/database/servers/db:main/users/app:read?confirm=app:read",
		wantPath:  "/v1/database/servers/db:main/users/app:read",
		wantQuery: "confirm=app:read",
		tool:      "database.user.delete", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
	{
		// The request's own escaping is decoded exactly once; the BFF escapes the
		// rebuilt path again.
		name: "escaped colon in id and account", method: http.MethodPut,
		path:     "/api/nodes/n1/v1/database/servers/db%3Amain/users/app%3Aread/password",
		body:     databaseUserPassword,
		wantPath: "/v1/database/servers/db:main/users/app:read/password",
		tool:     "database.password", risk: bff.ApprovalRiskDestructive,
		status: http.StatusNoContent,
	},
}

// TestAgentDatabaseAccountWrites pins the five account mutations in both address
// shapes: the agent path and query, the untouched body, the approval's
// tool/risk/actor, and the response the panel copies back.
func TestAgentDatabaseAccountWrites(t *testing.T) {
	for _, tc := range agentDatabaseAccountCases {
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
			// These routes require no validator: an absent If-Match must reach the
			// agent as absent rather than be invented by the panel.
			if got := client.req.Header.Get("If-Match"); got != "" {
				t.Fatalf("If-Match invented: %q", got)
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

// TestAgentDatabaseAccountHeaders keeps the account writes on the write
// whitelist: the JSON Content-Type, If-Match and Idempotency-Key cross, the
// panel's cookie, origin and browser approval token never do.
func TestAgentDatabaseAccountHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNoContent}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doDatabaseWrite(t, h, http.MethodDelete,
		"/api/v1/database/servers/db-main/users/app?confirm=app", "",
		map[string]string{
			"Content-Type":     "application/json",
			"If-Match":         `"dbserver:db-main:2"`,
			"Idempotency-Key":  "db-user-drop-1",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "If-Match": `"dbserver:db-main:2"`,
		"Idempotency-Key": "db-user-drop-1",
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

// TestAgentDatabaseAccountRejects is the exact-route guard: an unknown method,
// path, action word or malformed segment must never become a read or an
// approval for a different route. A server-level grants path is included: the
// agent's account grammar has no such route, so accepting it here would mint an
// approval for a path the agent answers 404.
func TestAgentDatabaseAccountRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/database/servers/db-main/users"},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users"},
		{http.MethodPatch, "/api/v1/database/servers/db-main/users"},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/app"},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/app"},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/app/grants"},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/app/password"},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/app/password"},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/app/grants/extra"},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/app/password/extra"},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/app/"},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/"},
		{http.MethodPost, "/api/v1/database/servers//users"},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/.?confirm=."},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/%2E%2E?confirm=.."},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/a%2Fb/password"},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/a%5Cb?confirm=a%5Cb"},
		{http.MethodPost, "/api/v1/database/servers/db%2Fmain/users"},
		{http.MethodPost, "/api/v1/database/servers/db-main/grants"},
		{http.MethodDelete, "/api/v1/database/servers/db-main/grants"},
		{http.MethodPost, "/api/v1/database/users"},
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

// TestAgentDatabaseAccountNoHomeNode keeps every /api/v1 account write
// fail-closed: without a home node the panel cannot know which node's engine is
// meant, so it answers 409 before reaching the BFF.
func TestAgentDatabaseAccountNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/database/servers/db-main/users", databaseUserCreateBody},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/app?confirm=app", ""},
		{http.MethodPost, "/api/v1/database/servers/db-main/users/app/grants", databaseUserGrantBody},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/app/grants", databaseUserRevokeBody},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/app/password", databaseUserPassword},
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

// TestAgentDatabaseAccountAgentUnauthorized: the agent's 401 is the panel's
// missing node credential, not an expired browser session, so it surfaces as 503
// on every account route.
func TestAgentDatabaseAccountAgentUnauthorized(t *testing.T) {
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/database/servers/db-main/users", databaseUserCreateBody},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/app?confirm=app", ""},
		{http.MethodDelete, "/api/v1/database/servers/db-main/users/app/grants", databaseUserRevokeBody},
		{http.MethodPut, "/api/v1/database/servers/db-main/users/app/password", databaseUserPassword},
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

// TestAgentDatabaseAccountBodyLimit keeps the account surface on the same 4 MiB
// bound as the other writes: exactly 4 MiB is forwarded byte for byte, one byte
// over is a 413 here rather than an approval the agent would have to reject.
func TestAgentDatabaseAccountBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", agentWriteBodyMax)
		rec := doDatabaseWrite(t, h, http.MethodPost,
			"/api/v1/database/servers/db-main/users", body, nil)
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
		rec := doDatabaseWrite(t, h, http.MethodPut,
			"/api/v1/database/servers/db-main/users/app/password",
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

// TestAgentDatabaseAccountForbidden: the write half is administrator-only, like
// the server/database/backup table, and an operator's attempt never reaches the
// agent.
func TestAgentDatabaseAccountForbidden(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/database/servers/db-main/users", strings.NewReader(databaseUserCreateBody))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), userKey{},
		auth.User{Username: "bob", Role: "operator"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "admin_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}
