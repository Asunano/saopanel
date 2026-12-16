package api

// Regression tests for the entrance auto-login reported after a failed login:
// the entrance GET used to notice any valid session and re-issue the gate, so
// "wrong password -> forgot -> refresh" reopened the panel. The entrance must
// always render its form; only a successful POST may mint the two cookies.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/gate"
)

// issuedAuthCookies reports whether the response tried to set either cookie.
// A clearing Set-Cookie (empty value, MaxAge < 0) also counts: neither the
// login page nor a failed attempt may touch them.
func issuedAuthCookies(rec *httptest.ResponseRecorder) (session, gateCookie bool) {
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case auth.SessionCookie:
			session = true
		case gate.Cookie:
			gateCookie = true
		}
	}
	return session, gateCookie
}

func assertNoAuthCookies(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	session, gateCookie := issuedAuthCookies(rec)
	if session || gateCookie {
		t.Fatalf("%s issued sp_session=%t sp_gate=%t: %v",
			what, session, gateCookie, rec.Result().Cookies())
	}
}

func postEntranceForm(t *testing.T, env *gateTestEnv, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	return rec
}

// A still-valid session must not turn the entrance into a silent auto-login.
func TestEntranceGetWithValidSessionShowsLogin(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-existing"] = true
	jar := map[string]string{auth.SessionCookie: "sess-existing"}

	for _, target := range []string{
		"/" + testEntrance,
		"/" + testEntrance + "?next=%2Fsite",
	} {
		rec := env.do(t, http.MethodGet, target, jar, map[string]string{"Accept": "text/html"})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (body %s)", target, rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != "" {
			t.Fatalf("GET %s redirected to %q", target, loc)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "登录到服务器管理面板") || !strings.Contains(body, `name="password"`) {
			t.Fatalf("GET %s did not render the login form: %s", target, body)
		}
		assertNoAuthCookies(t, rec, "entrance GET with a valid session")
	}

	// The session alone still cannot open the panel. The middleware may bounce
	// the navigation to the entrance, but the entrance no longer completes the
	// entry without a password.
	env.spaHi = false
	rec := env.do(t, http.MethodGet, "/", jar, map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusFound {
		t.Fatalf("GET / with only a session = %d, want 302 through the entrance", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/"+testEntrance) {
		t.Fatalf("GET / with only a session redirected to %q", loc)
	}
	assertNoAuthCookies(t, rec, "root redirect")
	if env.spaHi {
		t.Fatal("the SPA was served from a session without the gate")
	}
}

// The reported sequence: a wrong password, then "forgot password", then a
// refresh. None of those GETs may hand out a gate, so the panel stays closed.
func TestWrongPasswordForgotRefreshCannotEnter(t *testing.T) {
	env := newGateEnv(t, true)
	stale := map[string]string{auth.SessionCookie: "sess-stale"}

	form := url.Values{
		"username": {"admin"},
		"password": {"wrong-password"},
		"csrf":     {csrfToken(testEntrance, env.gate.Epoch())},
		"next":     {"/"},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "sess-stale"})
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "用户名或密码不正确") {
		t.Fatalf("wrong password body = %s", rec.Body.String())
	}
	assertNoAuthCookies(t, rec, "wrong password response")

	for _, target := range []string{
		"/" + testEntrance + "?forgot=1",
		"/" + testEntrance,
		"/" + testEntrance + "?next=%2Fsite",
	} {
		rec = env.do(t, http.MethodGet, target, stale, map[string]string{"Accept": "text/html"})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s with a stale session = %d, want 200", target, rec.Code)
		}
		assertNoAuthCookies(t, rec, "GET "+target)
		if env.spaHi {
			t.Fatalf("GET %s served the SPA", target)
		}
	}

	// With the stale cookie there is still no session, so the panel and the
	// session endpoint stay behind the closed gate.
	env.spaHi = false
	if rec := env.do(t, http.MethodGet, "/", stale, map[string]string{"Accept": "text/html"}); rec.Code != http.StatusNotFound {
		t.Fatalf("GET / after the failed login = %d, want 404", rec.Code)
	}
	if env.spaHi {
		t.Fatal("the SPA opened after a failed login")
	}
	if rec := env.do(t, http.MethodGet, "/api/auth/session", stale, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/auth/session after the failed login = %d, want 404", rec.Code)
	}
}

// The forgot form itself is public but grants nothing: the GET and a successful
// token reset both leave the browser without a session or gate.
func TestEntranceForgotIssuesNoAuthCookies(t *testing.T) {
	env := newGateEnv(t, true)

	rec := env.do(t, http.MethodGet, "/"+testEntrance+"?forgot=1", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="token"`) {
		t.Fatalf("forgot GET = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoAuthCookies(t, rec, "forgot GET")

	rec = postForgot(t, env, forgotForm(env, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), forgotSuccessMessage) {
		t.Fatalf("forgot POST = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoAuthCookies(t, rec, "successful forgot POST")
}

// A successful password login is the one path that still issues both cookies
// and redirects to next.
func TestEntranceLoginStillIssuesBothOnSuccess(t *testing.T) {
	env := newGateEnv(t, true)
	rec := env.signIn(t)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("login = %d %q, want 302 /", rec.Code, rec.Header().Get("Location"))
	}
	session, gateCookie := issuedAuthCookies(rec)
	if !session || !gateCookie {
		t.Fatalf("successful login cookies = %v, want sp_session and sp_gate", rec.Result().Cookies())
	}

	// Both cookies open the panel; neither alone does.
	jar := map[string]string{
		auth.SessionCookie: cookieValue(rec.Result().Cookies(), auth.SessionCookie),
		gate.Cookie:        cookieValue(rec.Result().Cookies(), gate.Cookie),
	}
	env.spaHi = false
	if rec := env.do(t, http.MethodGet, "/", jar, map[string]string{"Accept": "text/html"}); rec.Code != http.StatusOK || !env.spaHi {
		t.Fatalf("GET / after login = %d (spa=%t)", rec.Code, env.spaHi)
	}
}

// An SPA tab that already holds a valid session and gate keeps working: the
// session endpoint is not coupled to the entrance change. Without the gate the
// endpoint stays hidden, so it is not a second entrance.
func TestSessionEndpointStillWorksForValidSession(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true

	rec := env.do(t, http.MethodGet, "/api/auth/session", map[string]string{
		auth.SessionCookie: "sess-admin",
		gate.Cookie:        env.gate.Token(),
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("session with gate = %d (body %s)", rec.Code, rec.Body.String())
	}
	var resp sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("session body: %v", err)
	}
	if !resp.Authenticated || resp.User == nil || resp.User.Username != "admin" {
		t.Fatalf("session response = %+v", resp)
	}

	if rec := env.do(t, http.MethodGet, "/api/auth/session",
		map[string]string{auth.SessionCookie: "sess-admin"}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("session without gate = %d, want 404", rec.Code)
	}
}
