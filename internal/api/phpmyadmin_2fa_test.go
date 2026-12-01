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
)

func newPHPMyAdminPolicyHandler(upstream string, f *fakeAuth, policy bool) http.Handler {
	return New(Options{
		Logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:               f,
		Require2FAOnPublic: policy,
		PHPMyAdminURL:      upstream,
		SPA:                http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }),
	})
}

func adminFakeAuth() *fakeAuth {
	return &fakeAuth{
		hasUser:  true,
		user:     auth.User{ID: 1, Username: "admin", Role: "admin"},
		sessions: map[string]auth.User{},
	}
}

func TestPHPMyAdminPublicPolicyRequiresTwoFactor(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer upstream.Close()

	f := adminFakeAuth()
	f.totpStatus = auth.TOTPStatus{Enabled: false}
	h := newPHPMyAdminPolicyHandler(upstream.URL, f, true)

	t.Run("navigation", func(t *testing.T) {
		req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("content-type = %q", ct)
		}
		if !strings.Contains(rec.Body.String(), "需要两步验证") {
			t.Fatalf("body = %q", rec.Body.String())
		}
	})

	t.Run("fetch", func(t *testing.T) {
		req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var body errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "two_factor_setup_required" {
			t.Fatalf("code = %q", body.Error.Code)
		}
	})

	if called {
		t.Fatal("policy-blocked request reached phpMyAdmin upstream")
	}
}

func TestPHPMyAdminPublicPolicyAllowsTOTPEnabledFullSession(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	f := adminFakeAuth()
	f.totpStatus = auth.TOTPStatus{Enabled: true}
	h := newPHPMyAdminPolicyHandler(upstream.URL, f, true)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil))
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("status = %d called=%v body=%s", rec.Code, called, rec.Body.String())
	}
}

func TestPHPMyAdminPublicPolicyStatusErrorFailsClosed(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer upstream.Close()

	f := adminFakeAuth()
	f.totpStatusErr = errors.New("status unavailable")
	h := newPHPMyAdminPolicyHandler(upstream.URL, f, true)

	req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "two_factor_unavailable" {
		t.Fatalf("code = %q", body.Error.Code)
	}

	req = signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/", nil)
	req.Header.Set("Accept", "text/html")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("navigation status = %d", rec.Code)
	}
	if called {
		t.Fatal("status-error request reached phpMyAdmin upstream")
	}
}

func TestPHPMyAdminRejectsRestrictedSessionEvenWithTOTPEnabled(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer upstream.Close()

	f := adminFakeAuth()
	f.totpStatus = auth.TOTPStatus{Enabled: true}
	f.restricted = true
	h := newPHPMyAdminPolicyHandler(upstream.URL, f, true)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil))
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("status = %d called=%v body=%s", rec.Code, called, rec.Body.String())
	}
}
