package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func newPHPMyAdminHandler(t *testing.T, upstream string) http.Handler {
	t.Helper()
	return newPHPMyAdminHandlerRole(t, upstream, auth.User{ID: 1, Username: "admin", Role: "admin"})
}

func newPHPMyAdminHandlerRole(t *testing.T, upstream string, user auth.User) http.Handler {
	t.Helper()
	return New(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:          &fakeAuth{hasUser: true, user: user},
		PHPMyAdminURL: upstream,
		SPA:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }),
	})
}

func signedPHPMyAdminRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "panel.example"
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "test-token"})
	return req
}

func TestPHPMyAdminRequiresPanelSession(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer upstream.Close()

	h := newPHPMyAdminHandler(t, upstream.URL)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/phpmyadmin/", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if called {
		t.Fatal("upstream was called without a panel session")
	}
}

func TestPHPMyAdminRequiresAdminRole(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer upstream.Close()

	h := newPHPMyAdminHandlerRole(t, upstream.URL, auth.User{ID: 2, Username: "viewer", Role: "viewer"})

	t.Run("fetch", func(t *testing.T) {
		req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		var body errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "admin_required" {
			t.Fatalf("code = %q, want admin_required", body.Error.Code)
		}
	})

	t.Run("navigation", func(t *testing.T) {
		req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("content-type = %q", ct)
		}
		if !strings.Contains(rec.Body.String(), "需要管理员权限") {
			t.Fatalf("body = %q", rec.Body.String())
		}
	})

	if called {
		t.Fatal("non-admin request reached the upstream")
	}
}

func TestPHPMyAdminNavigationRedirectsToLogin(t *testing.T) {
	h := newPHPMyAdminHandler(t, "http://127.0.0.1:1")
	req := httptest.NewRequest(http.MethodGet, "/phpmyadmin/index.php?route=%2Fdatabase", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	want := "/login?next=%2Fphpmyadmin%2Findex.php%3Froute%3D%252Fdatabase"
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("location = %q, want %q", got, want)
	}
}

func TestPHPMyAdminStripsPrefixAndPanelCookies(t *testing.T) {
	var gotPath, gotQuery, gotCookie, gotHost, gotProto, gotPrefix, gotFor string
	var gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query().Encode()
		gotCookie, gotHost = r.Header.Get("Cookie"), r.Host
		gotProto, gotPrefix, gotFor = r.Header.Get("X-Forwarded-Proto"), r.Header.Get("X-Forwarded-Prefix"), r.Header.Get("X-Forwarded-For")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'")
		_, _ = w.Write([]byte("<html>ok</html>"))
	}))
	defer upstream.Close()

	req := signedPHPMyAdminRequest(http.MethodPost, "/phpmyadmin/index.php?route=%2F&db=a%26b",
		strings.NewReader("pma_username=admin"))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 127.0.0.1")
	req.AddCookie(&http.Cookie{Name: "pmaAuth-1", Value: "keep"})
	req.AddCookie(&http.Cookie{Name: "sp_gate", Value: "panel-gate"})

	rec := httptest.NewRecorder()
	newPHPMyAdminHandler(t, upstream.URL).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/index.php" || gotQuery != "db=a%26b&route=%2F" {
		t.Fatalf("upstream target = %s?%s", gotPath, gotQuery)
	}
	if gotBody != "pma_username=admin" || gotHost != "panel.example" {
		t.Fatalf("body=%q host=%q", gotBody, gotHost)
	}
	if gotCookie != "pmaAuth-1=keep" {
		t.Fatalf("upstream cookie = %q", gotCookie)
	}
	if gotProto != "https" || gotPrefix != "/phpmyadmin" {
		t.Fatalf("forwarded proto=%q prefix=%q", gotProto, gotPrefix)
	}
	if gotFor != "203.0.113.9" {
		t.Fatalf("x-forwarded-for = %q", gotFor)
	}
	wantCSP := "default-src 'self'; script-src 'self' 'unsafe-inline'"
	if csp := rec.Header().Values("Content-Security-Policy"); len(csp) != 1 || csp[0] != wantCSP {
		t.Fatalf("csp headers = %v, want exactly the upstream policy", csp)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("x-frame-options = %q, want SAMEORIGIN", got)
	}
	if got := rec.Header().Get("Permissions-Policy"); got != "geolocation=(), microphone=(), camera=()" {
		t.Fatalf("permissions-policy = %q", got)
	}
}

func TestPHPMyAdminRewritesRedirectsAndCookies(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/index.php?route=/&db=x")
		http.SetCookie(w, &http.Cookie{Name: "pmaAuth-1", Value: "abc", Path: "/", HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: "pma_lang", Value: "zh", Path: "/phpmyadmin/", HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: "upstream", Path: "/"})
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()

	rec := httptest.NewRecorder()
	newPHPMyAdminHandler(t, upstream.URL).ServeHTTP(rec,
		signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/phpmyadmin/index.php?route=/&db=x" {
		t.Fatalf("location = %q", got)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookies = %+v, want only phpMyAdmin cookies", cookies)
	}
	for _, c := range cookies {
		if c.Path != "/phpmyadmin/" {
			t.Fatalf("cookie %s path = %q", c.Name, c.Path)
		}
		if c.Name == auth.SessionCookie {
			t.Fatal("upstream tried to replace the panel session cookie")
		}
	}
}

func TestPHPMyAdminAddsTrailingSlash(t *testing.T) {
	h := newPHPMyAdminHandler(t, "http://127.0.0.1:1")
	req := signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin?db=a%26b", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/phpmyadmin/?db=a%26b" {
		t.Fatalf("location = %q", got)
	}
}

func TestPHPMyAdminRewritesAbsoluteSameHostLocation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://panel.example:8081/index.php?route=/server/sql")
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()

	rec := httptest.NewRecorder()
	newPHPMyAdminHandler(t, upstream.URL).ServeHTTP(rec,
		signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil))

	if got := rec.Header().Get("Location"); got != "/phpmyadmin/index.php?route=/server/sql" {
		t.Fatalf("location = %q", got)
	}
}

func TestPHPMyAdminKeepsUpstreamFramePolicy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	rec := httptest.NewRecorder()
	newPHPMyAdminHandler(t, upstream.URL).ServeHTTP(rec,
		signedPHPMyAdminRequest(http.MethodGet, "/phpmyadmin/index.php", nil))

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("x-frame-options = %q, want upstream DENY", got)
	}
}

func TestPHPMyAdminRejectsPublicUpstream(t *testing.T) {
	h := New(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:       true,
		PHPMyAdminURL: "http://example.com:8081",
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/phpmyadmin/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestPHPMyAdminDevModeBypassesAuth(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	h := New(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:       true,
		PHPMyAdminURL: upstream.URL,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/phpmyadmin/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 in dev mode", rec.Code)
	}
}
