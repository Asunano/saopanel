package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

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

func TestEntranceEscapesUsername(t *testing.T) {
	env := newGateEnv(t, true)
	form := url.Values{
		"username": {`<script>alert(1)</script>`},
		"password": {"wrong-password"},
		"csrf":     {csrfToken(testEntrance, env.gate.Epoch())},
	}
	req := httptest.NewRequest(http.MethodPost, "/"+testEntrance, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)

	body := rec.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("username was echoed unescaped:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("username missing from the failed-attempt page:\n%s", body)
	}
}

func TestSetupErrorMapping(t *testing.T) {
	if setupError(auth.ErrWeakPassword) == "" || setupError(auth.ErrUserExists) == "" ||
		setupError(errors.New("x")) == "" {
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
