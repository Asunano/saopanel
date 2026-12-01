package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/invoke"
)

type fakeAPIKeyAuth struct{ *fakeAuth }

func (f *fakeAPIKeyAuth) AuthenticateAPIKey(_ context.Context, token string) (auth.User, bool, error) {
	if token != "pk_valid" {
		return auth.User{}, false, nil
	}
	return auth.User{ID: 2, Username: "script", Role: "admin", APIKey: true}, true, nil
}

func TestSessionIssuesReadableCSRFCookie(t *testing.T) {
	h := New(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   &fakeAuth{hasUser: true, user: auth.User{ID: 1, Username: "admin", Role: "admin"}},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/session", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("session = %d", rec.Code)
	}
	c := cookieValue(rec.Result().Cookies(), CSRFCookie)
	if c == "" {
		t.Fatalf("no csrf cookie: %v", rec.Result().Cookies())
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name != CSRFCookie {
			continue
		}
		if cookie.HttpOnly {
			t.Fatal("csrf cookie must be readable by the SPA")
		}
		if cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
			t.Fatalf("csrf cookie flags = %+v", cookie)
		}
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestLoginRequiresCSRF(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*http.Request)
		status int
		code   string
	}{
		{name: "missing", status: http.StatusForbidden, code: "csrf_invalid"},
		{name: "wrong", mutate: func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: CSRFCookie, Value: "wrong"})
			r.Header.Set(csrfHeader, "also-wrong")
		}, status: http.StatusForbidden, code: "csrf_invalid"},
		{name: "correct", mutate: addTestCSRF, status: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newAuthHandler()
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
				strings.NewReader(`{"username":"admin","password":"saopanel2026"}`))
			req.Header.Set("Content-Type", "application/json")
			if tc.mutate != nil {
				tc.mutate(req)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if tc.code != "" && errorCode(t, rec) != tc.code {
				t.Fatalf("code = %q", errorCode(t, rec))
			}
			if tc.status == http.StatusOK {
				var session, csrf bool
				for _, c := range rec.Result().Cookies() {
					switch c.Name {
					case auth.SessionCookie:
						session = c.SameSite == http.SameSiteStrictMode
					case CSRFCookie:
						csrf = c.Value != "" && !c.HttpOnly
					}
				}
				if !session || !csrf {
					t.Fatalf("login cookies = %v", rec.Result().Cookies())
				}
			}
		})
	}
}

func TestCSRFBypassesSafeMethodsAndValidAPIKeys(t *testing.T) {
	authService := &fakeAPIKeyAuth{fakeAuth: &fakeAuth{
		hasUser: true, user: auth.User{ID: 1, Username: "admin", Role: "admin"},
	}}
	inv := &invokeCapture{env: invoke.Envelope{OK: true}, status: http.StatusOK}
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    authService,
		Invoker: inv,
		Modules: fakeModules{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/modules", nil)
	req.AddCookie(adminCookie())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET without csrf = %d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/invoke",
		strings.NewReader(`{"tool":"host.info"}`))
	req.Header.Set("Authorization", "Bearer pk_valid")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || inv.calls != 1 {
		t.Fatalf("bearer invoke = %d calls=%d body=%s", rec.Code, inv.calls, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/invoke",
		strings.NewReader(`{"tool":"host.info"}`))
	req.Header.Set("Authorization", "Bearer pk_forged")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("forged bearer = %d body=%s", rec.Code, rec.Body.String())
	}
	if inv.calls != 1 {
		t.Fatalf("forged bearer reached invoke: %d", inv.calls)
	}
}
