package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func forgotForm(e *gateTestEnv, overrides map[string]string) url.Values {
	form := url.Values{
		"csrf":     {csrfToken(testEntrance, e.gate.Epoch())},
		"mode":     {"forgot"},
		"next":     {"/"},
		"username": {"admin"},
		"token":    {"spr_test_token_value"},
		"password": {"NewPass#12345"},
		"confirm":  {"NewPass#12345"},
	}
	for key, value := range overrides {
		form.Set(key, value)
	}
	return form
}

func postForgot(t *testing.T, e *gateTestEnv, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance+"?forgot=1",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestEntranceForgotFormContract(t *testing.T) {
	e := newGateEnv(t, true)
	rec := e.do(t, http.MethodGet, "/"+testEntrance, nil, nil)
	body := rec.Body.String()
	if !strings.Contains(body, "忘记密码？") || !strings.Contains(body, "?forgot=1") {
		t.Fatalf("login page has no forgot link: %s", body)
	}
	rec = e.do(t, http.MethodGet, "/"+testEntrance+"?forgot=1", nil, nil)
	body = rec.Body.String()
	for _, want := range []string{
		"重置密码", `name="token"`, `name="mode" value="forgot"`,
		`name="confirm"`, `name="csrf"`, "返回登录",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("forgot form missing %q: %s", want, body)
		}
	}
	if cookieValue(rec.Result().Cookies(), auth.SessionCookie) != "" {
		t.Fatal("forgot GET issued a session")
	}
}

func TestEntranceForgotSuccessShowsLogin(t *testing.T) {
	e := newGateEnv(t, true)
	rec := postForgot(t, e, forgotForm(e, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "密码已重置，请使用新密码登录") ||
		!strings.Contains(body, `name="password"`) {
		t.Fatalf("success page is not the login form with notice: %s", body)
	}
	if cookieValue(rec.Result().Cookies(), auth.SessionCookie) != "" {
		t.Fatal("successful reset must not create a session")
	}
	if e.auth.resetCalls != 1 || e.auth.resetUsername != "admin" ||
		e.auth.resetToken != "spr_test_token_value" || e.auth.resetPassword != "NewPass#12345" {
		t.Fatalf("reset call = %+v", e.auth)
	}
}

func TestEntranceForgotErrorsAreGeneric(t *testing.T) {
	e := newGateEnv(t, true)
	e.auth.resetErr = auth.ErrResetTokenInvalid
	rec := postForgot(t, e, forgotForm(e, map[string]string{"token": "spr_wrong"}))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "用户名、令牌或密码不正确") {
		t.Fatalf("invalid token = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "spr_wrong") {
		t.Fatal("error page echoed the token")
	}
	e.auth.resetErr = auth.ErrPasswordPolicy
	rec = postForgot(t, e, forgotForm(e, nil))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "密码不符合要求") {
		t.Fatalf("policy = %d: %s", rec.Code, rec.Body.String())
	}
	e.auth.resetErr = nil
	calls := e.auth.resetCalls
	rec = postForgot(t, e, forgotForm(e, map[string]string{"confirm": "Other#12345"}))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "两次输入的密码不一致") {
		t.Fatalf("mismatch = %d: %s", rec.Code, rec.Body.String())
	}
	if e.auth.resetCalls != calls {
		t.Fatal("mismatched confirmation reached the reset service")
	}
	rec = postForgot(t, e, forgotForm(e, map[string]string{"token": ""}))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "请填写用户名") {
		t.Fatalf("missing token = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEntranceForgotRateLimit(t *testing.T) {
	e := newGateEnv(t, true)
	e.auth.resetErr = auth.ErrResetTokenInvalid
	for i := 0; i < 5; i++ {
		rec := postForgot(t, e, forgotForm(e, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, rec.Code)
		}
	}
	rec := postForgot(t, e, forgotForm(e, nil))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "尝试过于频繁") {
		t.Fatalf("rate limit = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordResetEndpointIsGateExempt(t *testing.T) {
	e := newGateEnv(t, true)
	body := `{"username":"admin","token":"spr_test_token_value","new_password":"NewPass#12345"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/password/reset", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	// No gate cookie and no CSRF header: the token in the body is the credential.
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("gate-exempt reset = %d: %s", rec.Code, rec.Body.String())
	}
}
