package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/config"
	"saopanel/internal/gate"
)

const testEntrance = "AbCdEfGhJk"

type gateAuth struct {
	hasUsers bool
	sessions map[string]bool
	setupErr error
}

func newGateAuth() *gateAuth { return &gateAuth{hasUsers: true, sessions: map[string]bool{}} }

func (f *gateAuth) HasUsers(context.Context) (bool, error) { return f.hasUsers, nil }

func (f *gateAuth) Setup(_ context.Context, name, _ string) (auth.User, error) {
	if f.setupErr != nil {
		return auth.User{}, f.setupErr
	}
	if f.hasUsers {
		return auth.User{}, auth.ErrUserExists
	}
	f.hasUsers = true
	return auth.User{ID: 1, Username: name, Role: "admin"}, nil
}

func (f *gateAuth) Login(_ context.Context, name, password, _, _ string) (auth.User, string, time.Time, error) {
	if password != "good-password" {
		return auth.User{}, "", time.Time{}, auth.ErrInvalidCredentials
	}
	tok := "sess-" + name
	f.sessions[tok] = true
	return auth.User{ID: 1, Username: name, Role: "admin"}, tok, time.Now().Add(time.Hour), nil
}

func (f *gateAuth) Session(_ context.Context, tok string) (auth.User, bool, error) {
	if f.sessions[tok] {
		return auth.User{ID: 1, Username: "admin", Role: "admin"}, true, nil
	}
	return auth.User{}, false, nil
}

func (f *gateAuth) Logout(_ context.Context, tok string) error {
	delete(f.sessions, tok)
	return nil
}

type gateTestEnv struct {
	h     http.Handler
	auth  *gateAuth
	gate  *gate.State
	logs  *bytes.Buffer
	spaHi bool
}

func newGateEnv(t *testing.T, enabled bool) *gateTestEnv {
	t.Helper()
	env := &gateTestEnv{auth: newGateAuth(), logs: &bytes.Buffer{}}
	var cfg config.Config
	cfg.HTTP.Path = testEntrance
	cfg.Security.Enabled = &enabled
	g, err := gate.New(cfg)
	if err != nil {
		t.Fatalf("gate.New: %v", err)
	}
	env.gate = g
	env.h = New(Options{
		Logger:  slog.New(slog.NewTextHandler(env.logs, nil)),
		Version: "test",
		Auth:    env.auth,
		Limiter: auth.NewLimiter(),
		Gate:    g,
		Agent:   http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) }),
		SPA: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			env.spaHi = true
			_, _ = w.Write([]byte(`<div id="app"></div>`))
		}),
	})
	return env
}

func (e *gateTestEnv) do(t *testing.T, method, target string, cookies map[string]string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if method == http.MethodPost {
		form := url.Values{}
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	for name, value := range cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestGateHidesRootUntilPassed(t *testing.T) {
	env := newGateEnv(t, true)

	rec := env.do(t, http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET / = %d, want 404", rec.Code)
	}
	if env.spaHi {
		t.Fatal("SPA served before the gate")
	}
	if strings.Contains(rec.Body.String(), "saopanel") {
		t.Fatalf("404 body leaks the product name: %s", rec.Body.String())
	}

	rec = env.do(t, http.MethodGet, "/"+testEntrance, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /<path> = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "登录") {
		t.Fatal("entrance page is not a login page")
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("content-type = %q", got)
	}

	// An arbitrary path is a 404 like any other: no hints about the entrance.
	for _, p := range []string{"/login", "/admin", "/" + testEntrance + "x", "/api/modules"} {
		if rec := env.do(t, http.MethodGet, p, nil, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestGateLoginOpensRoot(t *testing.T) {
	env := newGateEnv(t, true)

	form := url.Values{
		"username": {"admin"},
		"password": {"good-password"},
		"csrf":     {csrfToken(testEntrance, env.gate.Epoch())},
		"next":     {"/"},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("login = %d, want 302 (body %s)", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Fatalf("Location = %q, want /", loc)
	}
	cookies := rec.Result().Cookies()
	var haveSession, haveGate bool
	for _, c := range cookies {
		switch c.Name {
		case auth.SessionCookie:
			haveSession = c.HttpOnly && c.Path == "/" && c.MaxAge > 0
		case gate.Cookie:
			haveGate = c.HttpOnly && c.Path == "/" && c.MaxAge > 0 &&
				c.SameSite == http.SameSiteStrictMode
		}
	}
	if !haveSession || !haveGate {
		t.Fatalf("cookies = %v, want a session and a gate cookie", cookies)
	}

	// With both cookies the panel is at /, with no path in the URL.
	jar := map[string]string{auth.SessionCookie: "sess-admin", gate.Cookie: env.gate.Token()}
	rec = env.do(t, http.MethodGet, "/", jar, map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusOK || !env.spaHi {
		t.Fatalf("GET / after login = %d (spa=%t)", rec.Code, env.spaHi)
	}
}

func TestGateExpiredWithSessionRedirects(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true
	// A live session but no gate cookie: the admin's gate expired.
	rec := env.do(t, http.MethodGet, "/site", map[string]string{auth.SessionCookie: "sess-admin"},
		map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	want := "/" + testEntrance + "?next=%2Fsite"
	if loc := rec.Header().Get("Location"); loc != want {
		t.Fatalf("Location = %q, want %q", loc, want)
	}

	// Visiting the entrance with the session re-issues the gate and goes back.
	rec = env.do(t, http.MethodGet, "/"+testEntrance+"?next=%2Fsite",
		map[string]string{auth.SessionCookie: "sess-admin"}, map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/site" {
		t.Fatalf("entrance refresh = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(rec.Result().Cookies()) == 0 || rec.Result().Cookies()[0].Name != gate.Cookie {
		t.Fatalf("gate cookie not re-issued: %v", rec.Result().Cookies())
	}

	// No session either: 404, not a redirect.
	rec = env.do(t, http.MethodGet, "/site", nil, map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("logged-out GET /site = %d, want 404", rec.Code)
	}

	// An API call never turns into a redirect: the SPA would break.
	rec = env.do(t, http.MethodGet, "/api/modules", map[string]string{auth.SessionCookie: "sess-admin"}, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("API without gate = %d, want 404", rec.Code)
	}
}

func TestGateExemptions(t *testing.T) {
	env := newGateEnv(t, true)
	for _, p := range []string{"/healthz", "/api/health"} {
		if rec := env.do(t, http.MethodGet, p, nil, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 without cookies", p, rec.Code)
		}
	}
	if rec := env.do(t, http.MethodGet, "/agent", nil, nil); rec.Code != http.StatusSwitchingProtocols {
		t.Fatalf("GET /agent = %d, want the handler to run", rec.Code)
	}
}

func TestGateDisabled(t *testing.T) {
	env := newGateEnv(t, false)
	if rec := env.do(t, http.MethodGet, "/", nil, nil); rec.Code != http.StatusOK || !env.spaHi {
		t.Fatalf("GET / with gate off = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodGet, "/"+testEntrance, nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("entrance with gate off = %d, want 404", rec.Code)
	}
}

func TestEntrancePageSetupWhenNoUsers(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.hasUsers = false
	rec := env.do(t, http.MethodGet, "/"+testEntrance, nil, nil)
	if !strings.Contains(rec.Body.String(), "确认密码") {
		t.Fatal("first-run entrance does not ask for the account to be created")
	}

	form := url.Values{
		"username": {"admin"},
		"password": {"good-password"},
		"confirm":  {"good-password"},
		"csrf":     {csrfToken(testEntrance, env.gate.Epoch())},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("setup = %d, want 302 (body %s)", rec.Code, rec.Body.String())
	}
	if !env.auth.hasUsers {
		t.Fatal("account was not created")
	}
}

func TestEntranceRejectsBadCSRFAndCrossOrigin(t *testing.T) {
	env := newGateEnv(t, true)
	form := url.Values{"username": {"admin"}, "password": {"good-password"}, "csrf": {"wrong"}}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad csrf = %d, want 403", rec.Code)
	}

	form.Set("csrf", csrfToken(testEntrance, env.gate.Epoch()))
	req = httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d, want 403", rec.Code)
	}
}

func TestLogoutClearsBothCookies(t *testing.T) {
	env := newGateEnv(t, true)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "sess-admin"})
	req.AddCookie(&http.Cookie{Name: gate.Cookie, Value: env.gate.Token()})
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)

	var session, gateCleared bool
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			switch c.Name {
			case auth.SessionCookie:
				session = true
			case gate.Cookie:
				gateCleared = true
			}
		}
	}
	if !session || !gateCleared {
		t.Fatalf("logout cookies = %v", rec.Result().Cookies())
	}
}

func TestResetInvalidatesOldGate(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true
	old := env.gate.Token()
	if _, err := env.gate.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	// Old cookie alone: 404 at the root.
	if rec := env.do(t, http.MethodGet, "/", map[string]string{gate.Cookie: old}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("old gate cookie = %d, want 404", rec.Code)
	}
	// Old path is gone, new path works.
	if rec := env.do(t, http.MethodGet, "/"+testEntrance, nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("old entrance = %d, want 404", rec.Code)
	}
	if rec := env.do(t, http.MethodGet, "/"+env.gate.Path(), nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("new entrance = %d, want 200", rec.Code)
	}
	// A session survives the reset: only gates are invalidated.
	if rec := env.do(t, http.MethodGet, "/"+env.gate.Path(), map[string]string{auth.SessionCookie: "sess-admin"}, nil); rec.Code != http.StatusFound {
		t.Fatalf("session after reset = %d, want 302 through the new door", rec.Code)
	}
}

func TestAccessLogScrubsEntrance(t *testing.T) {
	env := newGateEnv(t, true)
	env.do(t, http.MethodGet, "/"+testEntrance, nil, nil)
	logs := env.logs.String()
	if strings.Contains(logs, testEntrance) {
		t.Fatalf("access log contains the entrance:\n%s", logs)
	}
	if !strings.Contains(logs, `path=/***`) {
		t.Fatalf("access log has no scrubbed marker:\n%s", logs)
	}
}

func TestEntranceSettingsAPI(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true
	jar := map[string]string{auth.SessionCookie: "sess-admin", gate.Cookie: env.gate.Token()}

	rec := env.do(t, http.MethodGet, "/api/security/entrance", jar, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `"token"`) {
		t.Fatalf("settings leak a token: %s", body)
	}
	if !strings.Contains(body, `"gate_ttl_sec":86400`) {
		t.Fatalf("default gate ttl missing: %s", body)
	}

	// TTL change is validated and persisted in memory.
	req := httptest.NewRequest(http.MethodPut, "/api/security/entrance",
		strings.NewReader(`{"gate_ttl":"1m"}`))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range jar {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ttl = %d (%s)", rec.Code, rec.Body.String())
	}
	if env.gate.TTL() != time.Minute {
		t.Fatalf("ttl = %v, want 1m", env.gate.TTL())
	}

	req = httptest.NewRequest(http.MethodPut, "/api/security/entrance",
		strings.NewReader(`{"gate_ttl":"eternity"}`))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range jar {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad ttl = %d, want 422", rec.Code)
	}

	// Reset returns the new path and hands the caller a working cookie.
	req = httptest.NewRequest(http.MethodPost, "/api/security/entrance/reset", nil)
	for k, v := range jar {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), env.gate.Path()) {
		t.Fatalf("reset body does not carry the new path: %s", rec.Body.String())
	}
	var fresh string
	for _, c := range rec.Result().Cookies() {
		if c.Name == gate.Cookie {
			fresh = c.Value
		}
	}
	if fresh == "" || !env.gate.Valid(fresh) {
		t.Fatal("reset did not issue a cookie for the new epoch")
	}
}

func TestSetupErrorMapping(t *testing.T) {
	if setupError(auth.ErrWeakPassword) == "" || setupError(errors.New("x")) == "" {
		t.Fatal("setupError returned an empty message")
	}
}

func TestSafeNext(t *testing.T) {
	for _, bad := range []string{"", "//evil.example", "http://evil.example", "evil"} {
		if got := safeNext(bad); got != "/" {
			t.Fatalf("safeNext(%q) = %q, want /", bad, got)
		}
	}
	if got := safeNext("/site?x=1"); got != "/site?x=1" {
		t.Fatalf("safeNext(/site?x=1) = %q", got)
	}
}
