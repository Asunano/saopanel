package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func adminCookie() *http.Cookie {
	return &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}
}

func authRequest(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		addTestCSRF(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error envelope: %v body=%s", err, rec.Body.String())
	}
	return body.Error.Code
}

func TestSessionRoutesRequireAuthAndAdmin(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/auth/sessions"},
		{http.MethodDelete, "/api/auth/sessions/pub-1"},
		{http.MethodPost, "/api/auth/2fa/recovery-codes"},
	} {
		rec := authRequest(t, h, tc.method, tc.path, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without cookie = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	f.user.Role = "viewer"
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/auth/sessions", ""},
		{http.MethodDelete, "/api/auth/sessions/pub-1", ""},
	} {
		rec := authRequest(t, h, tc.method, tc.path, tc.body, adminCookie())
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "admin_required" {
			t.Fatalf("%s %s as viewer = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Recovery codes are a per-account operation: a viewer may rotate its own
	// codes, but still cannot manage the device list.
	rec := authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
		`{"password":"x","code":"y"}`, adminCookie())
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer recovery codes = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestListSessionsReturnsSafeView(t *testing.T) {
	f := twoFactorAuth()
	f.sessionInfos = []auth.SessionInfo{{
		ID: "pub-current", CreatedAt: 100, LastSeen: 200, ExpiresAt: 300,
		IP: "203.0.113.5", UserAgent: "browser", Current: true,
	}}
	h := twoFactorHandler(f, false)
	rec := authRequest(t, h, http.MethodGet, "/api/auth/sessions", "", adminCookie())
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	var body struct {
		Sessions []auth.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Sessions) != 1 || body.Sessions[0].ID != "pub-current" || !body.Sessions[0].Current {
		t.Fatalf("sessions = %+v", body.Sessions)
	}
	if strings.Contains(rec.Body.String(), "token_hash") {
		t.Fatalf("response exposes token_hash: %s", rec.Body.String())
	}
}

func TestRestrictedSessionCannotManageSessionsOrRecoveryCodes(t *testing.T) {
	f := twoFactorAuth()
	f.restricted = true
	h := twoFactorHandler(f, false)

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/auth/sessions", ""},
		{http.MethodDelete, "/api/auth/sessions/pub-1", ""},
		{http.MethodPost, "/api/auth/2fa/recovery-codes", `{"password":"x","code":"y"}`},
	} {
		rec := authRequest(t, h, tc.method, tc.path, tc.body, adminCookie())
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "two_factor_setup_required" {
			t.Fatalf("%s %s restricted = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// Finishing setup must stay reachable.
	rec := authRequest(t, h, http.MethodGet, "/api/auth/2fa/status", "", adminCookie())
	if rec.Code != http.StatusOK {
		t.Fatalf("status restricted = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRevokeSessionMapsErrors(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)

	rec := authRequest(t, h, http.MethodDelete, "/api/auth/sessions/pub-2", "", adminCookie())
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d body=%s", rec.Code, rec.Body.String())
	}
	var okBody struct {
		Revoked string `json:"revoked"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okBody); err != nil || okBody.Revoked != "pub-2" {
		t.Fatalf("revoked body = %s err=%v", rec.Body.String(), err)
	}

	cases := []struct {
		err  error
		code int
		name string
	}{
		{auth.ErrCannotRevokeCurrentSession, http.StatusConflict, "cannot_revoke_current_session"},
		{auth.ErrSessionNotFound, http.StatusNotFound, "session_not_found"},
		{errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		f.revokeErr = tc.err
		rec := authRequest(t, h, http.MethodDelete, "/api/auth/sessions/pub-3", "", adminCookie())
		if rec.Code != tc.code || errorCode(t, rec) != tc.name {
			t.Fatalf("%v = %d body=%s", tc.err, rec.Code, rec.Body.String())
		}
	}
}
