package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/registry"
)

func twoFactorAuth() *fakeAuth {
	return &fakeAuth{
		hasUser:  true,
		user:     auth.User{ID: 1, Username: "admin", Role: "admin"},
		sessions: map[string]auth.User{},
	}
}

func twoFactorHandler(f *fakeAuth, policy bool) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
		Auth:    f,
		Limiter: auth.NewLimiter(),
		Modules: fakeModules{menus: []registry.Menu{
			{Name: "settings", Path: "/settings", Enabled: true},
		}},
		Nodes:              fakeNodes{},
		Require2FAOnPublic: policy,
	})
}

func TestLoginWithTOTPDoesNotCreateSessionUntilSecondFactor(t *testing.T) {
	f := twoFactorAuth()
	f.twoFactor = true
	f.validCode = "654321"
	h := twoFactorHandler(f, false)

	rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("password stage = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("password stage set cookies: %v", rec.Result().Cookies())
	}
	var challenge struct {
		Required  bool   `json:"two_factor_required"`
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	if !challenge.Required || challenge.Challenge == "" {
		t.Fatalf("challenge = %+v", challenge)
	}

	bad := postAuthJSON(t, h, "/api/auth/login/2fa",
		`{"challenge":"`+challenge.Challenge+`","code":"000000"}`)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad code = %d body=%s", bad.Code, bad.Body.String())
	}
	if len(bad.Result().Cookies()) != 0 {
		t.Fatalf("bad code set cookies: %v", bad.Result().Cookies())
	}

	good := postAuthJSON(t, h, "/api/auth/login/2fa",
		`{"challenge":"`+challenge.Challenge+`","code":"654321"}`)
	if good.Code != http.StatusOK {
		t.Fatalf("good code = %d body=%s", good.Code, good.Body.String())
	}
	cookies := good.Result().Cookies()
	if len(cookies) != 2 || cookies[0].Name != auth.SessionCookie {
		t.Fatalf("cookies = %v", cookies)
	}
}

func TestLoginRateLimitCoversPasswordAndSecondFactor(t *testing.T) {
	t.Run("password stage", func(t *testing.T) {
		f := twoFactorAuth()
		h := twoFactorHandler(f, false)
		for i := 0; i < 5; i++ {
			rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"wrong"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d", i, rec.Code)
			}
		}
		rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("locked password stage = %d body=%s", rec.Code, rec.Body.String())
		}
		var body errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "rate_limited" {
			t.Fatalf("code = %q", body.Error.Code)
		}
	})

	t.Run("second factor stage", func(t *testing.T) {
		f := twoFactorAuth()
		f.twoFactor = true
		f.validCode = "654321"
		h := twoFactorHandler(f, false)
		for i := 0; i < 5; i++ {
			first := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
			if first.Code != http.StatusAccepted {
				t.Fatalf("attempt %d password = %d", i, first.Code)
			}
			var challenge struct {
				Challenge string `json:"challenge"`
			}
			if err := json.Unmarshal(first.Body.Bytes(), &challenge); err != nil {
				t.Fatal(err)
			}
			bad := postAuthJSON(t, h, "/api/auth/login/2fa",
				`{"challenge":"`+challenge.Challenge+`","code":"000000"}`)
			if bad.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d code = %d", i, bad.Code)
			}
		}
		// The password stage was correct every time, but it must not Succeed
		// the limiter: the wrong codes accumulated and locked the IP.
		rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("locked second factor = %d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestPublicPolicyRestrictsSessionUntilTOTPEnabled(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, true)

	rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d body=%s", rec.Code, rec.Body.String())
	}
	cookie := rec.Result().Cookies()[0]
	if !strings.Contains(rec.Body.String(), `"two_factor_setup_required":true`) {
		t.Fatalf("login body = %s", rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
	req.AddCookie(cookie)
	sess := httptest.NewRecorder()
	h.ServeHTTP(sess, req)
	var info sessionResponse
	if err := json.Unmarshal(sess.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Authenticated || !info.TwoFactorSetupRequired {
		t.Fatalf("session = %+v", info)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/nodes", nil)
	req.AddCookie(cookie)
	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, req)
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("business API = %d body=%s", blocked.Code, blocked.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(blocked.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "two_factor_setup_required" {
		t.Fatalf("business code = %q", body.Error.Code)
	}

	for _, path := range []string{"/api/modules", "/api/auth/2fa/status"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		allowed := httptest.NewRecorder()
		h.ServeHTTP(allowed, req)
		if allowed.Code != http.StatusOK {
			t.Fatalf("%s = %d body=%s", path, allowed.Code, allowed.Body.String())
		}
	}
}

func TestPublicPolicyOffKeepsNormalLogin(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)
	rec := postAuthJSON(t, h, "/api/auth/login", `{"username":"admin","password":"saopanel2026"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d body=%s", rec.Code, rec.Body.String())
	}
	cookie := rec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodGet, "/api/nodes", nil)
	req.AddCookie(cookie)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != http.StatusOK {
		t.Fatalf("business API = %d body=%s", out.Code, out.Body.String())
	}
}

// A session created before the policy was turned on has no restricted bit.
// requireAuth must still check the runtime TOTP state and block business APIs.
func TestPublicPolicyBlocksLegacyFullSession(t *testing.T) {
	f := twoFactorAuth()
	f.sessions["full-admin"] = f.user
	f.totpStatus = auth.TOTPStatus{Enabled: false}
	h := twoFactorHandler(f, true)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "full-admin"}

	rec := getWithCookie(t, h, "/api/nodes", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("nodes = %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "two_factor_setup_required" {
		t.Fatalf("nodes code = %q", body.Error.Code)
	}
	for _, path := range []string{"/api/modules", "/api/auth/2fa/status"} {
		if rec := getWithCookie(t, h, path, cookie); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

// The same full session must be allowed while TOTP is enabled and blocked
// again the moment it is disabled. This is the runtime-state change the old
// restricted-bit-only check missed.
func TestPublicPolicyRechecksTOTPAfterDisable(t *testing.T) {
	f := twoFactorAuth()
	f.sessions["full-admin"] = f.user
	f.totpStatus = auth.TOTPStatus{Enabled: true}
	h := twoFactorHandler(f, true)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "full-admin"}

	if rec := getWithCookie(t, h, "/api/nodes", cookie); rec.Code != http.StatusOK {
		t.Fatalf("enabled nodes = %d body=%s", rec.Code, rec.Body.String())
	}
	f.totpStatus.Enabled = false
	if rec := getWithCookie(t, h, "/api/nodes", cookie); rec.Code != http.StatusForbidden {
		t.Fatalf("disabled nodes = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPublicPolicyStatusFailureIsFailClosed(t *testing.T) {
	f := twoFactorAuth()
	f.sessions["full-admin"] = f.user
	f.totpStatusErr = errors.New("status unavailable")
	h := twoFactorHandler(f, true)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "full-admin"}

	for _, path := range []string{"/api/nodes", "/api/modules", "/api/auth/2fa/status"} {
		if rec := getWithCookie(t, h, path, cookie); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func getWithCookie(t *testing.T, h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTwoFactorManagementRequiresSession(t *testing.T) {
	h := twoFactorHandler(twoFactorAuth(), false)
	for _, path := range []string{
		"/api/auth/2fa/status",
		"/api/auth/2fa/setup",
		"/api/auth/2fa/enable",
		"/api/auth/2fa/disable",
	} {
		method := http.MethodPost
		if path == "/api/auth/2fa/status" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		if method == http.MethodPost {
			addTestCSRF(req)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s = %d, want 401", path, rec.Code)
		}
	}
}

func TestTwoFactorManagementAllowsViewerButNotAPIKey(t *testing.T) {
	f := twoFactorAuth()
	f.user.Role = "viewer"
	h := twoFactorHandler(f, false)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}
	if rec := getWithCookie(t, h, "/api/auth/2fa/status", cookie); rec.Code != http.StatusOK {
		t.Fatalf("viewer status = %d body=%s", rec.Code, rec.Body.String())
	}

	key := twoFactorAuth()
	key.user.APIKey = true
	kh := twoFactorHandler(key, false)
	rec := getWithCookie(t, kh, "/api/auth/2fa/status", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("api key status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "session_required" {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestTwoFactorManagementFailuresUse422(t *testing.T) {
	f := twoFactorAuth()
	f.enableErr = auth.ErrInvalidSecondFactor
	f.disableErr = auth.ErrInvalidCredentials
	h := twoFactorHandler(f, false)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}

	rec := postAuthJSON(t, h, "/api/auth/2fa/enable", `{"code":"000000"}`, cookie)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("enable = %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "invalid_code" {
		t.Fatalf("enable code = %q", body.Error.Code)
	}

	rec = postAuthJSON(t, h, "/api/auth/2fa/disable", `{"password":"x","code":"y"}`, cookie)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("disable = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "invalid_credentials" {
		t.Fatalf("disable code = %q", body.Error.Code)
	}
}

func TestDisableTwoFactorRateLimit(t *testing.T) {
	f := twoFactorAuth()
	f.disableErr = auth.ErrInvalidCredentials
	h := twoFactorHandler(f, false)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}

	for i := 0; i < 5; i++ {
		rec := postAuthJSON(t, h, "/api/auth/2fa/disable",
			`{"password":"wrong","code":"000000"}`, cookie)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d = %d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec := postAuthJSON(t, h, "/api/auth/2fa/disable",
		`{"password":"wrong","code":"000000"}`, cookie)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked disable = %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "rate_limited" {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestDisableTwoFactorSuccessResponseUnchanged(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}
	rec := postAuthJSON(t, h, "/api/auth/2fa/disable",
		`{"password":"good","code":"123456"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
