package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func newPasswordHandler(t *testing.T) (http.Handler, *auth.Service) {
	t.Helper()
	svc := newRBACService(t)
	return newRBACHandler(t, svc, nil), svc
}

func createUserHTTP(t *testing.T, h http.Handler, admin *http.Cookie, username, password, role string) auth.UserInfo {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/auth/users",
		fmt.Sprintf(`{"username":%q,"password":%q,"role":%q}`, username, password, role),
		admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s = %d: %s", username, rec.Code, rec.Body.String())
	}
	var body struct {
		User auth.UserInfo `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.User
}

func TestSelfPasswordChangeHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	first := rbacLoginCookie(t, h, "admin", "saopanel2026")
	second := rbacLoginCookie(t, h, "admin", "saopanel2026")

	rec := doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"wrong","new_password":"Changed#12345"}`, first, "")
	assertPasswordError(t, rec, http.StatusUnauthorized, "invalid_current_password")
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"saopanel2026","new_password":"saopanel2026"}`, first, "")
	assertPasswordError(t, rec, http.StatusUnprocessableEntity, "password_unchanged")
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"saopanel2026","new_password":"short"}`, first, "")
	assertPasswordError(t, rec, http.StatusUnprocessableEntity, "password_policy")
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"saopanel2026","new_password":"Changed#12345"}`, first, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("change = %d: %s", rec.Code, rec.Body.String())
	}
	var result struct {
		SessionsRevoked    int  `json:"sessions_revoked"`
		MustChangePassword bool `json:"must_change_password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.SessionsRevoked != 1 || result.MustChangePassword {
		t.Fatalf("result = %+v", result)
	}
	if rec := doJSON(t, h, http.MethodGet, "/api/modules", "", second, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other session = %d, want 401", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/api/modules", "", first, ""); rec.Code != http.StatusOK {
		t.Fatalf("current session = %d, want 200", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/api/auth/login",
		`{"username":"admin","password":"saopanel2026"}`, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password login = %d", rec.Code)
	}
	rbacLoginCookie(t, h, "admin", "Changed#12345")
}

func TestSelfPasswordChangeRejectsAPIKey(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	key := createAdminKeyHTTP(t, h, admin)
	rec := doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"saopanel2026","new_password":"Changed#12345"}`, nil, key)
	assertPasswordError(t, rec, http.StatusForbidden, "session_required")
}

func TestAdminResetPasswordHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	target := createUserHTTP(t, h, admin, "alice", "Operator#12345", "operator")
	path := fmt.Sprintf("/api/auth/users/%d/password", target.ID)
	rec := doJSON(t, h, http.MethodPost, path,
		`{"current_password":"wrong","password":"Reset#12345"}`, admin, "")
	assertPasswordError(t, rec, http.StatusUnauthorized, "invalid_current_password")
	rec = doJSON(t, h, http.MethodPost, path, `{"password":"Reset#12345"}`, admin, "")
	assertPasswordError(t, rec, http.StatusUnprocessableEntity, "invalid_args")
	rec = doJSON(t, h, http.MethodPost, path,
		`{"current_password":"saopanel2026","password":"Reset#12345"}`, admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d: %s", rec.Code, rec.Body.String())
	}
	var result struct {
		ForceChange bool `json:"force_change"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.ForceChange {
		t.Fatal("force_change default must be true")
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/auth/login",
		`{"username":"alice","password":"Operator#12345"}`, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old target password = %d", rec.Code)
	}
	targetCookie := loginMustChangeCookie(t, h, "alice", "Reset#12345")

	rec = doJSON(t, h, http.MethodGet, "/api/auth/session", "", targetCookie, "")
	var session sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if !session.MustChangePassword {
		t.Fatalf("session = %+v", session)
	}
	assertPasswordError(t, doJSON(t, h, http.MethodGet, "/api/modules", "", targetCookie, ""),
		http.StatusForbidden, "password_change_required")
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"Reset#12345","new_password":"Chosen#12345"}`, targetCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("forced change = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/api/modules", "", targetCookie, ""); rec.Code != http.StatusOK {
		t.Fatalf("after forced change = %d", rec.Code)
	}
}

func TestAdminResetPasswordRejectsAPIKey(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	target := createUserHTTP(t, h, admin, "alice", "Operator#12345", "operator")
	key := createAdminKeyHTTP(t, h, admin)
	rec := doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password", target.ID),
		`{"current_password":"saopanel2026","password":"Reset#12345"}`, nil, key)
	assertPasswordError(t, rec, http.StatusForbidden, "session_required")
	rec = doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password-reset-token", target.ID),
		`{"current_password":"saopanel2026"}`, nil, key)
	assertPasswordError(t, rec, http.StatusForbidden, "session_required")
}

func createAdminKeyHTTP(t *testing.T, h http.Handler, admin *http.Cookie) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/auth/api-keys",
		`{"name":"ci","role":"admin"}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Token
}

func assertPasswordError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error envelope: %v body=%s", err, rec.Body.String())
	}
	if body.Error.Code != code {
		t.Fatalf("code = %q, want %q: %s", body.Error.Code, code, rec.Body.String())
	}
}

func TestOperatorSelfPasswordChangeHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createUserHTTP(t, h, admin, "alice", "Operator#12345", "operator")
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	rec := doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"Operator#12345","new_password":"Changed#12345"}`, operator, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator change = %d: %s", rec.Code, rec.Body.String())
	}
	rbacLoginCookie(t, h, "alice", "Changed#12345")
}

func TestPasswordSecretsNeverReachRequestLogs(t *testing.T) {
	svc := newRBACService(t)
	var logs bytes.Buffer
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(&logs, nil)),
		Auth:    svc,
		Limiter: auth.NewLimiter(),
	})
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	target := createUserHTTP(t, h, admin, "bob", "Operator#12345", "viewer")
	grant, err := svc.IssuePasswordResetToken(context.Background(), 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodPost, "/api/auth/password",
		`{"current_password":"saopanel2026","new_password":"Changed#12345"}`, admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("self change = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		fmt.Sprintf(`{"username":"bob","token":%q,"new_password":"Reset#12345"}`, grant.Token), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("token reset = %d: %s", rec.Code, rec.Body.String())
	}
	text := logs.String()
	for _, secret := range []string{"saopanel2026", "Changed#12345", "Operator#12345",
		"Reset#12345", grant.Token} {
		if strings.Contains(text, secret) {
			t.Fatalf("request log leaks %q: %s", secret, text)
		}
	}
}

func loginMustChangeCookie(t *testing.T, h http.Handler, username, password string) *http.Cookie {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"username":%q,"password":%q}`, username, password), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s = %d: %s", username, rec.Code, rec.Body.String())
	}
	var body struct {
		MustChangePassword bool      `json:"must_change_password"`
		User               auth.User `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.MustChangePassword || !body.User.MustChangePassword {
		t.Fatalf("login did not expose must_change_password: %s", rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	t.Fatal("login set no session cookie")
	return nil
}
