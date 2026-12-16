package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/store"
	"saopanel/pkg/tool"
)

type rbacModule struct{ tools []tool.Tool }

func (m rbacModule) Name() string                      { return "rbac" }
func (m rbacModule) Meta() registry.Meta               { return registry.Meta{Title: "rbac"} }
func (m rbacModule) Depends() []string                 { return nil }
func (m rbacModule) Register(*registry.Registry) error { return nil }
func (m rbacModule) Start(context.Context) error       { return nil }
func (m rbacModule) Stop(context.Context) error        { return nil }
func (m rbacModule) Tools() []tool.Tool                { return m.tools }

// rbacModules satisfies both the menu lister and the HTTP provider so the
// router mounts fake module endpoints for the central role gate tests.
type rbacModules struct {
	menus    []registry.Menu
	handlers map[string]http.Handler
}

func (m rbacModules) AllMenus() []registry.Menu { return m.menus }
func (m rbacModules) HTTPHandlers() map[string]http.Handler {
	return m.handlers
}

func newRBACService(t *testing.T) *auth.Service {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "rbac.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := auth.New(db.SQL())
	if _, err := svc.Setup(context.Background(), "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return svc
}

func newRBACHandler(t *testing.T, svc *auth.Service, invoker Invoker) http.Handler {
	t.Helper()
	reg := registry.New()
	err := reg.Register(rbacModule{tools: []tool.Tool{
		{Name: "rbac.read", Risk: tool.RiskRead, Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		}},
		{Name: "rbac.write", Risk: tool.RiskWrite, Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		}},
		{Name: "rbac.destroy", Risk: tool.RiskDestructive, Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		}},
	}})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if invoker == nil {
		invoker = invoke.NewDispatcher(reg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	// Only modules that exist after P7: a fake mount for a deleted module would
	// keep exercising a gate entry the router no longer has.
	handlers := map[string]http.Handler{}
	for _, name := range []string{"docker", "monitor", "settings", "ai"} {
		handlers[name] = okHandler
	}
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    svc,
		Limiter: auth.NewLimiter(),
		Invoker: invoker,
		// The central role gate sits on the module mount; these tests mount the
		// fake module handlers directly, so every write still reaches
		// moduleHTTPGate.
		Modules: rbacModules{
			menus: []registry.Menu{
				{Name: "rbac", Title: "rbac", Path: "/rbac", Component: "rbac", Enabled: true},
			},
			handlers: handlers,
		},
	})
}

func rbacLoginCookie(t *testing.T, h http.Handler, user, pass string) *http.Cookie {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, user, pass)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	addTestCSRF(req)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s = %d: %s", user, rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	t.Fatalf("login %s set no session cookie", user)
	return nil
}

func doJSON(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie,
	bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		addTestCSRF(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUserAdminRoutes(t *testing.T) {
	svc := newRBACService(t)
	h := newRBACHandler(t, svc, nil)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")

	rec := doJSON(t, h, http.MethodPost, "/api/auth/users",
		`{"username":"alice","password":"Operator#12345","role":"operator"}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/api/auth/users", "", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list users = %d: %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Users []auth.UserInfo `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Users) != 2 || !listed.Users[0].Self {
		t.Fatalf("users = %+v", listed.Users)
	}

	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	rec = doJSON(t, h, http.MethodGet, "/api/auth/users", "", operator, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator list users = %d, want 403", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPatch, fmt.Sprintf("/api/auth/users/%d", listed.Users[0].ID),
		`{"role":"viewer"}`, admin, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("demote last admin = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, fmt.Sprintf("/api/auth/users/%d", listed.Users[0].ID),
		"", admin, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete self = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password", listed.Users[1].ID),
		`{"current_password":"saopanel2026","password":"short"}`, admin, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("weak reset = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password", listed.Users[1].ID),
		`{"current_password":"saopanel2026","password":"Reset#12345"}`, admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAPIKeyHTTPAuth(t *testing.T) {
	svc := newRBACService(t)
	h := newRBACHandler(t, svc, nil)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")

	rec := doJSON(t, h, http.MethodPost, "/api/auth/api-keys",
		`{"name":"viewer-ci","role":"viewer"}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Token, "pk_") {
		t.Fatalf("token = %q", created.Token)
	}

	rec = doJSON(t, h, http.MethodGet, "/api/auth/users", "", nil, created.Token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer key users = %d, want 403", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/modules", "", nil, created.Token)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer key modules = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/invoke", `{"tool":"rbac.write"}`, nil, created.Token)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "permission_denied") {
		t.Fatalf("viewer key write = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAPIKeyDestructiveScope(t *testing.T) {
	svc := newRBACService(t)
	h := newRBACHandler(t, svc, nil)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	adminKey := createAdminKey(t, h, admin, "admin-ci")
	rec := doJSON(t, h, http.MethodGet, "/api/auth/users", "", nil, adminKey)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "session_required") {
		t.Fatalf("admin key user list = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/auth/api-keys",
		`{"name":"escalate","role":"admin"}`, nil, adminKey)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin key minted another key = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/invoke", `{"tool":"rbac.destroy"}`, nil, adminKey)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "destructive") {
		t.Fatalf("admin key without scope = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/auth/api-keys",
		`{"name":"admin-destructive","role":"admin","scopes":["destructive"]}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create scoped key = %d: %s", rec.Code, rec.Body.String())
	}
	var scoped struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &scoped); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, http.MethodPost, "/api/invoke", `{"tool":"rbac.destroy"}`, nil, scoped.Token)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "approval_required") {
		t.Fatalf("scoped admin key destroy = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/api/auth/users", "", nil, scoped.Token)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "session_required") {
		t.Fatalf("scoped admin key user list = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestModuleHTTPRoleGate(t *testing.T) {
	svc := newRBACService(t)
	ctx := context.Background()
	if _, err := svc.CreateUser(ctx, "admin", auth.UserCreate{
		Username: "operator1", Password: "Operator#12345", Role: auth.RoleOperator,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(ctx, "admin", auth.UserCreate{
		Username: "readonly", Password: "Viewer#12345", Role: auth.RoleViewer,
	}); err != nil {
		t.Fatal(err)
	}
	h := newRBACHandler(t, svc, nil)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	operator := rbacLoginCookie(t, h, "operator1", "Operator#12345")
	viewer := rbacLoginCookie(t, h, "readonly", "Viewer#12345")

	cases := []struct {
		name   string
		method string
		path   string
		cookie *http.Cookie
		want   int
	}{
		{"viewer read monitor", http.MethodGet, "/api/monitor/overview", viewer, http.StatusOK},
		{"viewer write monitor", http.MethodPost, "/api/monitor/overview", viewer, http.StatusForbidden},
		{"viewer write docker", http.MethodPost, "/api/docker/containers", viewer, http.StatusForbidden},
		{"operator write docker", http.MethodPost, "/api/docker/containers", operator, http.StatusForbidden},
		{"admin write docker", http.MethodPost, "/api/docker/containers", admin, http.StatusOK},
		{"operator read ai", http.MethodGet, "/api/ai/conversations", operator, http.StatusForbidden},
		{"admin read ai", http.MethodGet, "/api/ai/conversations", admin, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, h, tc.method, tc.path, "", tc.cookie, "")
			if rec.Code != tc.want {
				t.Fatalf("%s %s = %d, want %d: %s", tc.method, tc.path,
					rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestModuleHTTPAPIKeyGate(t *testing.T) {
	svc := newRBACService(t)
	h := newRBACHandler(t, svc, nil)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	plain := createAdminKey(t, h, admin, "plain")

	rec := doJSON(t, h, http.MethodGet, "/api/monitor/overview", "", nil, plain)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key read monitor = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/api/docker/containers", "", nil, plain)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("plain key write docker = %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodPost, "/api/auth/api-keys",
		`{"name":"scoped","role":"admin","scopes":["destructive"]}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create scoped key = %d: %s", rec.Code, rec.Body.String())
	}
	var scoped struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &scoped); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, http.MethodPost, "/api/docker/containers", "", nil, scoped.Token)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped key write docker = %d: %s", rec.Code, rec.Body.String())
	}
	// settings is admin-session-only: a script key may not rewrite panel.yaml
	// even with the destructive scope.
	rec = doJSON(t, h, http.MethodPost, "/api/settings/panel", "", nil, scoped.Token)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "admin_required") {
		t.Fatalf("scoped key write settings = %d: %s", rec.Code, rec.Body.String())
	}
}

func createAdminKey(t *testing.T, h http.Handler, admin *http.Cookie, name string) string {
	t.Helper()
	// The scoped key is created separately by the caller when it needs the
	// destructive scope; this helper keeps the default (no scope) path short.
	body := fmt.Sprintf(`{"name":%q,"role":"admin"}`, name)
	rec := doJSON(t, h, http.MethodPost, "/api/auth/api-keys", body, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create admin key = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Token
}
