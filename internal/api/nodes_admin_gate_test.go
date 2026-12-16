package api

// P4a admin gate: the BFF v1 write surface shares its entry points with the
// read proxy, so the role check lives inside each write handler instead of a
// router middleware. These tests exercise it through a real login session and a
// real API key, because the gate reads the principal requireAuth attached.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

// newBFFAdminGateHandler wires a real auth service plus the proxy fakes so a
// request reaches the same middleware chain production uses.
func newBFFAdminGateHandler(t *testing.T) (http.Handler, *auth.Service, *proxyBFF) {
	t.Helper()
	svc := newRBACService(t)
	if _, err := svc.CreateUser(context.Background(), "admin", auth.UserCreate{
		Username: "alice", Password: "Operator#12345", Role: auth.RoleOperator,
	}); err != nil {
		t.Fatalf("create operator: %v", err)
	}
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    svc,
		Limiter: auth.NewLimiter(),
		Nodes:   newProxyNodes(),
		BFF:     client,
	})
	return h, svc, client
}

// TestBFFWriteRequiresAdmin covers every v1 write handler entry: one operator
// request per domain must stop at the gate, before the BFF sees anything.
func TestBFFWriteRequiresAdmin(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")

	cases := []struct{ name, method, path, body string }{
		{"files write", http.MethodPut, "/api/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello"},
		{"files upload", http.MethodPost, "/api/v1/files/upload?path=%2Fsrv%2Fapp.txt", "hello"},
		{"files touch", http.MethodPost, "/api/v1/files/touch", `{"path":"/srv/app.txt"}`},
		{"files move", http.MethodPost, "/api/v1/files/move", `{"paths":["/srv/a"],"dest":"/srv/b"}`},
		{"files batch delete", http.MethodPost, "/api/v1/files/delete", `{"paths":["/srv/a"]}`},
		{"chunked upload init", http.MethodPost, "/api/v1/files/uploads", `{}`},
		{"chunked upload chunk", http.MethodPut,
			"/api/v1/files/uploads/0123456789abcdef0123456789abcdef/chunks/0", "hello"},
		{"chunked upload complete", http.MethodPost,
			"/api/v1/files/uploads/0123456789abcdef0123456789abcdef/complete", ""},
		{"chunked upload cancel", http.MethodDelete,
			"/api/v1/files/uploads/0123456789abcdef0123456789abcdef", ""},
		{"image upload init", http.MethodPost, "/api/v1/images/uploads", `{}`},
		{"image upload chunk", http.MethodPut,
			"/api/v1/images/uploads/0123456789abcdef0123456789abcdef/chunks/0", "hello"},
		{"image upload complete", http.MethodPost,
			"/api/v1/images/uploads/0123456789abcdef0123456789abcdef/complete", ""},
		{"image upload cancel", http.MethodDelete,
			"/api/v1/images/uploads/0123456789abcdef0123456789abcdef", ""},
		{"site create", http.MethodPost, "/api/v1/sites", `{}`},
		{"site delete", http.MethodDelete, "/api/v1/sites/web1?confirm=web1", ""},
		{"site database bind", http.MethodPost, "/api/v1/sites/web1/databases", `{}`},
		{"app install", http.MethodPost, "/api/v1/apps/app1/install", ""},
		{"app index refresh", http.MethodPost, "/api/v1/apps/index/refresh", ""},
		{"cron create", http.MethodPost, "/api/v1/cron/tasks", `{}`},
		{"cron run", http.MethodPost, "/api/v1/cron/tasks/t1/run", ""},
		{"database server create", http.MethodPost, "/api/v1/database/servers", `{}`},
		{"database restore", http.MethodPost, "/api/v1/database/backups/b1/restore", `{}`},
		{"container create", http.MethodPost, "/api/v1/containers", `{"image":"nginx:alpine"}`},
		{"container action", http.MethodPost, "/api/v1/containers/c1/start", ""},
		{"image pull", http.MethodPost, "/api/v1/images/pull", ""},
		{"compose save", http.MethodPut, "/api/v1/compose/p1", `{}`},
		{"security firewall plan", http.MethodPost, "/api/v1/security/firewall/plan", `{}`},
		{"security firewall schedule", http.MethodPost, "/api/v1/security/firewall/changes", `{}`},
		{"security ssh dry-run", http.MethodPost, "/api/v1/security/ssh", `{"dry_run":true}`},
		{"service action", http.MethodPost, "/api/v1/services/nginx/restart", ""},
		{"process kill", http.MethodDelete, "/api/v1/processes/123?confirm=123", ""},
		{"job cancel", http.MethodPost, "/api/v1/jobs/job_1/cancel", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client.calls = 0
			rec := doJSON(t, h, tc.method, tc.path, tc.body, operator, "")
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "admin_required" {
				t.Fatalf("code = %q, want admin_required", code)
			}
			if client.calls != 0 {
				t.Fatalf("operator write reached the BFF %d time(s)", client.calls)
			}
		})
	}
}

// TestBFFWriteAdminStillProxies is the positive half: an administrator session
// keeps the original behaviour, including the approval tool the agent checks.
func TestBFFWriteAdminStillProxies(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")

	client.calls = 0
	rec := doJSON(t, h, http.MethodPut,
		"/api/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin write = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("admin write reached the BFF %d time(s), want 1", client.calls)
	}
	if client.req.Approval == nil || client.req.Approval.Tool != "files.write" {
		t.Fatalf("approval = %+v, want files.write", client.req.Approval)
	}
}

// TestBFFReadsStayAvailableToOperator keeps GET/HEAD outside the gate, in both
// address shapes.
func TestBFFReadsStayAvailableToOperator(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/nodes/n1/v1/sites"},
		{http.MethodGet, "/api/v1/security/firewall"},
		{http.MethodGet, "/api/v1/firewall/inventory"},
		{http.MethodGet, "/api/v1/jobs/job_1"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client.calls = 0
			rec := doJSON(t, h, tc.method, tc.path, "", operator, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("%s %s reached the BFF %d time(s), want 1", tc.method, tc.path, client.calls)
			}
		})
	}
}

// TestBFFSiteReadPostsStayAvailableToOperator records the one deliberate
// exemption: the site probe and preview are POSTs with read semantics, change
// nothing on the node, and remain available to every signed-in role.
func TestBFFSiteReadPostsStayAvailableToOperator(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")

	for _, path := range []string{"/api/v1/sites/web1/probe", "/api/v1/sites/preview"} {
		t.Run(path, func(t *testing.T) {
			client.calls = 0
			rec := doJSON(t, h, http.MethodPost, path, `{}`, operator, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s = %d: %s", path, rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("POST %s reached the BFF %d time(s), want 1", path, client.calls)
			}
		})
	}
}

// TestBFFAdminAPIKeyPasses pins the requireAdmin semantics: a script key whose
// role is admin may write, while an operator key is still refused. The gate
// does not require an interactive session.
func TestBFFAdminAPIKeyPasses(t *testing.T) {
	h, svc, client := newBFFAdminGateHandler(t)

	_, adminToken, err := svc.CreateAPIKey(context.Background(), "admin", auth.APIKeyCreate{
		Name: "ci", Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin key: %v", err)
	}
	client.calls = 0
	rec := doJSON(t, h, http.MethodPost, "/api/v1/files/directories",
		`{"path":"/srv/app"}`, nil, adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin key write = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("admin key write reached the BFF %d time(s), want 1", client.calls)
	}

	_, operatorToken, err := svc.CreateAPIKey(context.Background(), "admin", auth.APIKeyCreate{
		Name: "ci-operator", Role: auth.RoleOperator,
	})
	if err != nil {
		t.Fatalf("create operator key: %v", err)
	}
	client.calls = 0
	rec = doJSON(t, h, http.MethodPost, "/api/v1/files/directories",
		`{"path":"/srv/app"}`, nil, operatorToken)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator key write = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "admin_required" {
		t.Fatalf("code = %q, want admin_required", code)
	}
	if client.calls != 0 {
		t.Fatalf("operator key write reached the BFF %d time(s)", client.calls)
	}
}

// TestBFFFileReadsRequireAdmin is P9-5's read gate: the file manager is a
// full-root capability, so an operator session must not list or read it.
func TestBFFFileReadsRequireAdmin(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	for _, path := range []string{"/api/v1/files/roots", "/api/v1/files?path=%2Froot"} {
		client.calls = 0
		rec := doJSON(t, h, http.MethodGet, path, "", operator, "")
		if rec.Code != http.StatusForbidden || client.calls != 0 {
			t.Fatalf("operator GET %s = %d calls=%d, want 403/0", path, rec.Code, client.calls)
		}
		rec = doJSON(t, h, http.MethodGet, path, "", admin, "")
		if rec.Code != http.StatusOK || client.calls != 1 {
			t.Fatalf("admin GET %s = %d calls=%d, want 200/1", path, rec.Code, client.calls)
		}
	}
}

// TestBFFRedisWritesRequireAdmin extends the gate to the Redis management
// surface: every mutation and the backup download are administrator-only.
func TestBFFRedisWritesRequireAdmin(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	writes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/redis/keys", `{"key":"k","type":"string","value":"v"}`},
		{http.MethodPut, "/api/v1/redis/keys", `{"key":"k","type":"string","value":"v"}`},
		{http.MethodPost, "/api/v1/redis/keys/delete", `{"keys":["k"],"confirm":"DELETE"}`},
		{http.MethodPost, "/api/v1/redis/keys/expire", `{"keys":["k"],"ttl_seconds":60}`},
		{http.MethodPost, "/api/v1/redis/flush", `{"confirm":"FLUSHDB"}`},
		{http.MethodPost, "/api/v1/redis/backups", `{}`},
		{http.MethodDelete, "/api/v1/redis/backups/redis-20260201-030405.rdb?confirm=redis-20260201-030405.rdb", ""},
		{http.MethodGet, "/api/v1/redis/backups/redis-20260201-030405.rdb/download", ""},
		{http.MethodPost, "/api/v1/redis/connections", `{"id":"c1","name":"n","host":"127.0.0.1","port":6379}`},
		{http.MethodDelete, "/api/v1/redis/connections/c1?confirm=c1", ""},
	}
	for _, tc := range writes {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client.calls = 0
			rec := doJSON(t, h, tc.method, tc.path, tc.body, operator, "")
			if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
				t.Fatalf("status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
			}
			if client.calls != 0 {
				t.Fatalf("operator reached the BFF %d time(s)", client.calls)
			}
		})
	}
}
