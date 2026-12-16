package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/gate"
)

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
	rec := env.signIn(t)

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

// TestGateInvalidatedByEpoch is the reset contract: the token's HMAC covers
// path_epoch and is keyed by the path, so resetting the entrance invalidates
// every cookie issued before it. Replaying the old sp_gate on "/" must be an
// ordinary 404, not a redirect to the new door (06 §3.2.1).
func TestGateInvalidatedByEpoch(t *testing.T) {
	env := newGateEnv(t, true)

	// 1. Sign in through the entrance; that is what issues sp_gate.
	rec := env.signIn(t)
	oldGate := cookieValue(rec.Result().Cookies(), gate.Cookie)
	if oldGate == "" {
		t.Fatal("login did not issue sp_gate")
	}

	// 2. Reset the entrance as the logged-in admin: epoch 1 -> 2.
	rec = env.do(t, http.MethodPost, "/api/security/entrance/reset",
		map[string]string{auth.SessionCookie: "sess-admin", gate.Cookie: oldGate}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if env.gate.Epoch() != 2 {
		t.Fatalf("epoch = %d, want 2", env.gate.Epoch())
	}
	freshGate := cookieValue(rec.Result().Cookies(), gate.Cookie)

	// 3. The old cookie alone is worth no more than a random path: 404.
	if rec := env.do(t, http.MethodGet, "/", map[string]string{
		gate.Cookie: oldGate,
	}, map[string]string{"Accept": "text/html"}); rec.Code != http.StatusNotFound {
		t.Fatalf("old sp_gate on / = %d, want 404", rec.Code)
	}
	if env.spaHi {
		t.Fatal("the SPA was served to a revoked gate cookie")
	}

	// Even with the surviving session the old cookie never opens "/"; rule 5
	// then bounces the browser to the *new* entrance.
	rec = env.do(t, http.MethodGet, "/", map[string]string{
		auth.SessionCookie: "sess-admin", gate.Cookie: oldGate,
	}, map[string]string{"Accept": "text/html"})
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound ||
		!strings.HasPrefix(loc, "/"+env.gate.Path()+"?") {
		t.Fatalf("old sp_gate + session = %d %q, want a redirect through the new door", rec.Code, loc)
	}

	// 4. The cookie handed out by the reset itself still works.
	if rec := env.do(t, http.MethodGet, "/", map[string]string{
		auth.SessionCookie: "sess-admin", gate.Cookie: freshGate,
	}, map[string]string{"Accept": "text/html"}); rec.Code != http.StatusOK {
		t.Fatalf("new sp_gate on / = %d, want 200", rec.Code)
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

	// The entrance never trusts the session: it shows the login form and issues
	// nothing, even for the valid session that was just redirected here. The
	// gate is only handed out by a successful POST.
	rec = env.do(t, http.MethodGet, "/"+testEntrance+"?next=%2Fsite",
		map[string]string{auth.SessionCookie: "sess-admin"}, map[string]string{"Accept": "text/html"})
	if rec.Code != http.StatusOK {
		t.Fatalf("entrance refresh = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("entrance refresh redirected to %q", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("entrance GET issued cookies: %v", rec.Result().Cookies())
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

func TestLogoutClearsBothCookies(t *testing.T) {
	env := newGateEnv(t, true)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "sess-admin"})
	req.AddCookie(&http.Cookie{Name: gate.Cookie, Value: env.gate.Token()})
	addTestCSRF(req)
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
	// A session survives the reset (only gates are invalidated), but the new
	// entrance still asks for the password instead of minting a gate.
	if rec := env.do(t, http.MethodGet, "/"+env.gate.Path(), map[string]string{auth.SessionCookie: "sess-admin"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("session after reset = %d, want the login form", rec.Code)
	}
}

func TestGateLoginSecondFactor(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.twoFactor = true
	env.auth.validCode = "654321"

	rec := env.signIn(t)
	if rec.Code != http.StatusOK {
		t.Fatalf("password stage = %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Header().Get("Set-Cookie"), auth.SessionCookie) {
		t.Fatalf("password stage issued a session: %v", rec.Result().Cookies())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="challenge"`) || !strings.Contains(body, `name="code"`) {
		t.Fatalf("entrance page is not a second-factor form: %s", body)
	}
	challenge := between(body, `name="challenge" value="`, `"`)
	if challenge == "" {
		t.Fatalf("challenge missing from page: %s", body)
	}

	form := url.Values{
		"csrf":      {csrfToken(testEntrance, env.gate.Epoch())},
		"next":      {"/"},
		"challenge": {challenge},
		"code":      {"654321"},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("second factor = %d body=%s", rec.Code, rec.Body.String())
	}
	var session, gateCookie bool
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case auth.SessionCookie:
			session = true
		case gate.Cookie:
			gateCookie = true
		}
	}
	if !session || !gateCookie {
		t.Fatalf("cookies after second factor = %v", rec.Result().Cookies())
	}
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return ""
	}
	return s[:j]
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
