package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/registry"
)

type fakeAuth struct {
	hasUser bool
	user    auth.User
	token   string
}

func (f *fakeAuth) HasUsers(context.Context) (bool, error) { return f.hasUser, nil }

func (f *fakeAuth) Setup(_ context.Context, username, password string) (auth.User, error) {
	if f.hasUser {
		return auth.User{}, auth.ErrUserExists
	}
	f.hasUser = true
	f.user = auth.User{ID: 1, Username: username, Role: "admin"}
	return f.user, nil
}

func (f *fakeAuth) Login(_ context.Context, username, password, _, _ string) (auth.User, string, time.Time, error) {
	if username != f.user.Username || password != "saopanel2026" {
		return auth.User{}, "", time.Time{}, auth.ErrInvalidCredentials
	}
	return f.user, "test-token", time.Now().Add(time.Hour), nil
}

func (f *fakeAuth) Session(_ context.Context, token string) (auth.User, bool, error) {
	if token == "test-token" {
		return f.user, true, nil
	}
	return auth.User{}, false, nil
}

func (f *fakeAuth) Logout(context.Context, string) error { return nil }

type fakeModules struct{ menus []registry.Menu }

func (f fakeModules) AllMenus() []registry.Menu { return f.menus }

func newAuthHandler() http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
		Auth: &fakeAuth{
			hasUser: true,
			user:    auth.User{ID: 1, Username: "admin", Role: "admin"},
		},
		Limiter: auth.NewLimiter(),
		Modules: fakeModules{menus: []registry.Menu{
			{Name: "dashboard", Title: "首页", Icon: "home", Group: "概览", Order: 10, Path: "/dashboard", Component: "home", Enabled: true},
			{Name: "system", Title: "系统", Icon: "cpu", Group: "系统", Order: 20, Path: "/system", Enabled: true},
			{Name: "site", Title: "站点", Icon: "globe", Group: "应用", Order: 30, Path: "/site", Enabled: false},
		}},
	})
}

func TestProtectedAPIsRequireSession(t *testing.T) {
	for _, path := range []string{"/api/nodes", "/api/modules"} {
		rec := httptest.NewRecorder()
		newAuthHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", path, rec.Code)
		}
		var body errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "unauthenticated" {
			t.Fatalf("%s code = %q", path, body.Error.Code)
		}
	}
}

func TestSessionEndpointReportsSetupAndLogin(t *testing.T) {
	h := New(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   &fakeAuth{},
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/session", nil))
	var s sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Authenticated || !s.SetupRequired {
		t.Fatalf("fresh panel session = %+v", s)
	}
}

func TestLoginSetsHttpOnlyCookieAndUnlocksModules(t *testing.T) {
	h := newAuthHandler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"saopanel2026"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookie {
		t.Fatalf("cookies = %+v", cookies)
	}
	c := cookies[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("cookie flags = %+v", c)
	}

	// Same cookie now opens the module list.
	req = httptest.NewRequest(http.MethodGet, "/api/modules", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("modules status = %d", rec.Code)
	}
	var body modulesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Modules) != 3 || body.Modules[0].Component != "home" {
		t.Fatalf("modules = %+v", body.Modules)
	}
	if body.Modules[2].Name != "site" || body.Modules[2].Enabled {
		t.Fatalf("disabled module must still be listed with enabled=false: %+v", body.Modules[2])
	}
	if len(body.Disabled) != 1 || body.Disabled[0] != "site" {
		t.Fatalf("disabled = %v", body.Disabled)
	}
	if len(body.Groups) != 2 || body.Groups[0] != "概览" {
		t.Fatalf("groups = %v", body.Groups)
	}
}

func TestLoginRejectsBadPassword(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	newAuthHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestDevModeBypassesAuth(t *testing.T) {
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Nodes:   fakeNodes{},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("dev mode status = %d, want 200", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/session", nil))
	var s sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Authenticated || !s.Dev {
		t.Fatalf("dev session = %+v", s)
	}
}
