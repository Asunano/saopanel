package api

import (
	"bytes"
	"context"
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

// gateAuth is a hand-written Auth: the entrance tests care about cookies and
// redirects, not about argon2 or SQL.
type gateAuth struct {
	hasUsers   bool
	sessions   map[string]bool
	setupErr   error
	twoFactor  bool
	challenge  string
	validCode  string
	totpStatus auth.TOTPStatus
	apiKeys    map[string]auth.User
	// Password reset stubs: gateAuth doubles as a PasswordManager so the
	// entrance forgot form can be driven without argon2 or SQL.
	resetErr      error
	resetCalls    int
	resetUsername string
	resetToken    string
	resetPassword string
}

func newGateAuth() *gateAuth {
	return &gateAuth{
		hasUsers: true,
		sessions: map[string]bool{},
		apiKeys:  map[string]auth.User{},
	}
}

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

func (f *gateAuth) Login(_ context.Context, in auth.LoginInput) (auth.LoginResult, error) {
	name, password := in.Username, in.Password
	if password != "good-password" {
		return auth.LoginResult{}, auth.ErrInvalidCredentials
	}
	if f.twoFactor {
		f.challenge = "gate-challenge"
		return auth.LoginResult{
			TwoFactorRequired: true,
			Challenge:         f.challenge,
			ChallengeExpires:  time.Now().Add(5 * time.Minute),
		}, nil
	}
	tok := "sess-" + name
	f.sessions[tok] = true
	return auth.LoginResult{
		User:    auth.User{ID: 1, Username: name, Role: "admin"},
		Token:   tok,
		Expires: time.Now().Add(time.Hour),
	}, nil
}

func (f *gateAuth) LoginSecondFactor(_ context.Context, challenge, code, _, _ string) (auth.LoginResult, error) {
	if f.challenge == "" || challenge != f.challenge || code != f.validCode {
		return auth.LoginResult{}, auth.ErrInvalidCredentials
	}
	tok := "sess-admin-2fa"
	f.sessions[tok] = true
	return auth.LoginResult{
		User:    auth.User{ID: 1, Username: "admin", Role: "admin"},
		Token:   tok,
		Expires: time.Now().Add(time.Hour),
	}, nil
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

func (f *gateAuth) TOTPStatusFor(context.Context, int64) (auth.TOTPStatus, error) {
	return f.totpStatus, nil
}

func (f *gateAuth) AuthenticateAPIKey(_ context.Context, token string) (auth.User, bool, error) {
	u, ok := f.apiKeys[token]
	return u, ok, nil
}

func (f *gateAuth) BeginTOTPSetupFor(context.Context, int64) (auth.TOTPSetup, error) {
	return auth.TOTPSetup{}, nil
}

func (f *gateAuth) EnableTOTPFor(context.Context, int64, string, string) (auth.TOTPEnableResult, error) {
	return auth.TOTPEnableResult{}, nil
}

func (f *gateAuth) DisableTOTPFor(context.Context, int64, string, string) error { return nil }

func (f *gateAuth) ListSessions(context.Context, string) ([]auth.SessionInfo, error) {
	return nil, nil
}

func (f *gateAuth) RevokeSession(context.Context, string, string) error { return nil }

func (f *gateAuth) RegenerateRecoveryCodesFor(context.Context, int64, string, string) (auth.TOTPRecoveryResult, error) {
	return auth.TOTPRecoveryResult{}, nil
}

func (f *gateAuth) ChangeOwnPassword(context.Context, int64, string, string, string) (int64, error) {
	return 0, f.resetErr
}

func (f *gateAuth) AdminResetPassword(context.Context, int64, int64, string, string, bool) (int64, error) {
	return 0, f.resetErr
}

func (f *gateAuth) IssuePasswordResetToken(context.Context, int64, int64, string) (auth.PasswordResetGrant, error) {
	return auth.PasswordResetGrant{}, f.resetErr
}

func (f *gateAuth) ResetPasswordWithToken(_ context.Context, username, token, password string) (int64, error) {
	f.resetCalls++
	f.resetUsername, f.resetToken, f.resetPassword = username, token, password
	if f.resetErr != nil {
		return 0, f.resetErr
	}
	return 1, nil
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
	cfg.Security.Entrance.Path = testEntrance
	cfg.Security.Entrance.Enabled = &enabled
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
		Nodes:   fakeNodes{},
		Modules: fakeModules{mcp: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		})},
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
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions &&
		!isEntrance(target, testEntrance) {
		addTestCSRF(req)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// signIn posts the entrance form with the right CSRF value and returns the
// response that carries the two cookies.
func (e *gateTestEnv) signIn(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"username": {"admin"},
		"password": {"good-password"},
		"csrf":     {csrfToken(testEntrance, e.gate.Epoch())},
		"next":     {"/"},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func cookieValue(cookies []*http.Cookie, name string) string {
	for _, c := range cookies {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}
