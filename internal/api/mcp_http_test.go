package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
)

func mcpTestHandler(mcp http.Handler) http.Handler {
	return mcpTestHandlerWithAuth(&fakeAuth{
		hasUser: true,
		user:    auth.User{ID: 1, Username: "admin", Role: "admin"},
	}, mcp)
}

func mcpTestHandlerWithAuth(svc *fakeAuth, mcp http.Handler) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    svc,
		Modules: fakeModules{mcp: mcp},
	})
}

func TestRootMCPOnlyAllowsPOST(t *testing.T) {
	h := mcpTestHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" {
		t.Fatalf("GET /mcp = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRootMCPUsesAdminSessionAndCSRF(t *testing.T) {
	called := false
	h := mcpTestHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.AddCookie(adminCookie())
	addTestCSRF(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || !called {
		t.Fatalf("POST /mcp = %d called=%v body=%s", rec.Code, called, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.AddCookie(adminCookie())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_invalid" {
		t.Fatalf("POST /mcp without csrf = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRootMCPUnavailableWithoutProvider(t *testing.T) {
	h := mcpTestHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.AddCookie(adminCookie())
	addTestCSRF(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "mcp_unavailable" {
		t.Fatalf("POST /mcp = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRootMCPAcceptsAPIKeyWithoutCSRF(t *testing.T) {
	var got approval.Principal
	h := mcpTestHandlerWithAuth(&fakeAuth{
		hasUser: true,
		user:    auth.User{ID: 1, Username: "admin", Role: "admin"},
		apiKeys: map[string]auth.User{
			"pk_viewer": {Username: "key:viewer", Role: auth.RoleViewer, APIKey: true, KeyName: "viewer"},
		},
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = approval.PrincipalFrom(r.Context())
		w.WriteHeader(http.StatusAccepted)
	}))
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer pk_viewer")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("viewer key = %d body=%s", rec.Code, rec.Body.String())
	}
	if got.Role != auth.RoleViewer || !got.APIKey || got.Actor != "key:viewer" {
		t.Fatalf("principal = %+v", got)
	}
}

func TestRootMCPRejectsMissingAndInvalidKeys(t *testing.T) {
	called := false
	h := mcpTestHandlerWithAuth(&fakeAuth{
		hasUser: true,
		user:    auth.User{ID: 1, Username: "admin", Role: "admin"},
	}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusAccepted)
	}))

	cases := []struct {
		name   string
		bearer string
		code   string
	}{
		{name: "missing", code: "unauthenticated"},
		{name: "empty key", bearer: "pk_missing", code: "invalid_api_key"},
		{name: "not a key", bearer: "not-a-key", code: "invalid_api_key"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != tc.code {
			t.Fatalf("%s = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}
	if called {
		t.Fatal("unauthenticated MCP reached the handler")
	}
}
