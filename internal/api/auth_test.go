package api

import (
	"context"
	"crypto/tls"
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
	hasUser       bool
	user          auth.User
	token         string
	restricted    bool
	twoFactor     bool
	challenge     string
	validCode     string
	totpStatus    auth.TOTPStatus
	totpStatusErr error
	totpUserID    int64
	setupStarted  auth.TOTPSetup
	enableResult  auth.TOTPEnableResult
	enableErr     error
	disableErr    error
	sessions      map[string]auth.User
	sessionInfos  []auth.SessionInfo
	listErr       error
	revokeErr     error
	recovery      auth.TOTPRecoveryResult
	recoveryErr   error
	apiKeys       map[string]auth.User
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

func (f *fakeAuth) Login(_ context.Context, in auth.LoginInput) (auth.LoginResult, error) {
	if in.Username != f.user.Username || in.Password != "saopanel2026" {
		return auth.LoginResult{}, auth.ErrInvalidCredentials
	}
	if f.twoFactor {
		f.challenge = "test-challenge"
		return auth.LoginResult{
			TwoFactorRequired: true,
			Challenge:         f.challenge,
			ChallengeExpires:  time.Now().Add(5 * time.Minute),
		}, nil
	}
	u := f.user
	u.Restricted = in.RestrictedIfNoSecondFactor
	token := "test-token"
	if u.Restricted {
		token = "test-restricted"
	}
	f.token = token
	f.restricted = u.Restricted
	if f.sessions == nil {
		f.sessions = map[string]auth.User{}
	}
	f.sessions[token] = u
	return auth.LoginResult{User: u, Token: token, Expires: time.Now().Add(time.Hour)}, nil
}

func (f *fakeAuth) LoginSecondFactor(_ context.Context, challenge, code, _, _ string) (auth.LoginResult, error) {
	if f.challenge == "" || challenge != f.challenge || code != f.validCode {
		return auth.LoginResult{}, auth.ErrInvalidCredentials
	}
	u := f.user
	token := "test-token-2fa"
	f.token = token
	if f.sessions == nil {
		f.sessions = map[string]auth.User{}
	}
	f.sessions[token] = u
	return auth.LoginResult{User: u, Token: token, Expires: time.Now().Add(time.Hour)}, nil
}

func (f *fakeAuth) Session(_ context.Context, token string) (auth.User, bool, error) {
	if u, ok := f.sessions[token]; ok {
		return u, true, nil
	}
	if token == "test-token" {
		u := f.user
		u.Restricted = f.restricted
		return u, true, nil
	}
	if token == f.token && token != "" {
		u := f.user
		u.Restricted = f.restricted
		return u, true, nil
	}
	return auth.User{}, false, nil
}

func (f *fakeAuth) Logout(context.Context, string) error { return nil }

func (f *fakeAuth) TOTPStatusFor(_ context.Context, userID int64) (auth.TOTPStatus, error) {
	f.totpUserID = userID
	return f.totpStatus, f.totpStatusErr
}

func (f *fakeAuth) BeginTOTPSetupFor(context.Context, int64) (auth.TOTPSetup, error) {
	return f.setupStarted, nil
}

func (f *fakeAuth) EnableTOTPFor(_ context.Context, _ int64, _, _ string) (auth.TOTPEnableResult, error) {
	return f.enableResult, f.enableErr
}

func (f *fakeAuth) DisableTOTPFor(_ context.Context, _ int64, _, _ string) error {
	return f.disableErr
}

func (f *fakeAuth) ListSessions(context.Context, string) ([]auth.SessionInfo, error) {
	return f.sessionInfos, f.listErr
}

func (f *fakeAuth) RevokeSession(context.Context, string, string) error { return f.revokeErr }

func (f *fakeAuth) RegenerateRecoveryCodesFor(context.Context, int64, string, string) (auth.TOTPRecoveryResult, error) {
	return f.recovery, f.recoveryErr
}

func (f *fakeAuth) AuthenticateAPIKey(_ context.Context, token string) (auth.User, bool, error) {
	u, ok := f.apiKeys[token]
	return u, ok, nil
}

type fakeModules struct {
	menus []registry.Menu
	mcp   http.Handler
}

func (f fakeModules) AllMenus() []registry.Menu { return f.menus }
func (f fakeModules) MCPHandler() http.Handler  { return f.mcp }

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
	addTestCSRF(req)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}

	cookies := rec.Result().Cookies()
	var c *http.Cookie
	for _, candidate := range cookies {
		if candidate.Name == auth.SessionCookie {
			c = candidate
		}
	}
	if c == nil {
		t.Fatalf("cookies = %+v", cookies)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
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

func TestLoginCookieSecureFollowsTrustedProxyPolicy(t *testing.T) {
	cases := []struct {
		name       string
		remote     string
		proto      string
		useTLS     bool
		trusted    []string
		wantSecure bool
	}{
		{name: "direct TLS", remote: "198.51.100.10:4321", useTLS: true, wantSecure: true},
		{name: "default loopback proxy", remote: "127.0.0.1:4321", proto: "https", wantSecure: true},
		{name: "default IPv6 loopback proxy", remote: "[::1]:4321", proto: "https", wantSecure: true},
		{name: "trusted non-loopback proxy", remote: "10.2.3.4:4321", proto: "https",
			trusted: []string{"10.0.0.0/8"}, wantSecure: true},
		{name: "trusted proxy reports http", remote: "10.2.3.4:4321", proto: "http",
			trusted: []string{"10.0.0.0/8"}},
		{name: "untrusted proxy forged header", remote: "198.51.100.10:4321", proto: "https",
			trusted: []string{"10.0.0.0/8"}},
		{name: "explicit empty trusted proxies", remote: "127.0.0.1:4321", proto: "https",
			trusted: []string{}},
		{name: "explicit list excludes loopback", remote: "127.0.0.1:4321", proto: "https",
			trusted: []string{"10.0.0.0/8"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cookie := loginCookie(t, tc.remote, tc.proto, tc.useTLS, tc.trusted)
			if cookie.Secure != tc.wantSecure {
				t.Fatalf("cookie Secure = %v, want %v", cookie.Secure, tc.wantSecure)
			}
		})
	}
}

func loginCookie(t *testing.T, remote, proto string, useTLS bool, trusted []string) *http.Cookie {
	t.Helper()
	h := New(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:           &fakeAuth{hasUser: true, user: auth.User{ID: 1, Username: "admin", Role: "admin"}},
		Limiter:        auth.NewLimiter(),
		TrustedProxies: trusted,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"saopanel2026"}`))
	req.RemoteAddr = remote
	addTestCSRF(req)
	if proto != "" {
		req.Header.Set("X-Forwarded-Proto", proto)
	}
	if useTLS {
		req.TLS = &tls.ConnectionState{}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var session *http.Cookie
	for _, c := range cookies {
		if c.Name == auth.SessionCookie {
			session = c
		}
	}
	if session == nil {
		t.Fatalf("cookies = %+v, want a session cookie", cookies)
	}
	return session
}

func TestLoginRejectsBadPassword(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	addTestCSRF(req)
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
