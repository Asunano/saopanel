package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/auth"
)

// gateAPIKeyEnv is the gate-enabled router with one valid script key. The gate
// only checks the pk_ prefix; AuthenticateAPIKey is what turns pk_valid into a
// principal, exactly as the real service does.
func gateAPIKeyEnv(t *testing.T) *gateTestEnv {
	t.Helper()
	env := newGateEnv(t, true)
	env.auth.apiKeys["pk_valid"] = auth.User{
		ID: 2, Username: "key:script", Role: auth.RoleAdmin, APIKey: true, KeyName: "script",
	}
	return env
}

func gateRequest(env *gateTestEnv, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	return rec
}

func TestGateAPIKeyReachesAPIWithoutGateCookie(t *testing.T) {
	env := gateAPIKeyEnv(t)

	// No key: still the indistinguishable entrance 404.
	rec := env.do(t, http.MethodGet, "/api/nodes", nil, nil)
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("no key /api/nodes = %d body=%s, want gate 404", rec.Code, rec.Body.String())
	}

	// A valid key is the credential: no gate cookie needed, handler answers.
	rec = env.do(t, http.MethodGet, "/api/nodes", nil,
		map[string]string{"Authorization": "Bearer pk_valid"})
	if rec.Code != http.StatusOK {
		t.Fatalf("pk_valid /api/nodes = %d body=%s, want 200", rec.Code, rec.Body.String())
	}

	// An invalid key must get through the gate only to fail auth with 401,
	// never a gate 404 (which would make the key look like a bad path).
	rec = env.do(t, http.MethodGet, "/api/nodes", nil,
		map[string]string{"Authorization": "Bearer pk_bad"})
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("pk_bad /api/nodes = %d body=%s, want 401 invalid_api_key", rec.Code, rec.Body.String())
	}

	// A session cookie is not a key and does not open the gate by itself.
	env.auth.sessions["sess-admin"] = true
	rec = env.do(t, http.MethodGet, "/api/nodes", map[string]string{auth.SessionCookie: "sess-admin"}, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cookie-only /api/nodes = %d, want gate 404", rec.Code)
	}
}

func TestGateAPIKeyReachesMCPAndBypassesCSRF(t *testing.T) {
	env := gateAPIKeyEnv(t)

	// Without a credential /mcp stays behind the gate.
	rec := gateRequest(env, http.MethodPost, "/mcp", nil)
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("no key /mcp = %d body=%s, want gate 404", rec.Code, rec.Body.String())
	}

	// Valid key with no CSRF cookie or header reaches the MCP handler.
	rec = gateRequest(env, http.MethodPost, "/mcp",
		map[string]string{"Authorization": "Bearer pk_valid"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pk_valid /mcp = %d body=%s, want handler 202", rec.Code, rec.Body.String())
	}

	// Invalid key reaches auth and is rejected there.
	rec = gateRequest(env, http.MethodPost, "/mcp",
		map[string]string{"Authorization": "Bearer pk_bad"})
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("pk_bad /mcp = %d body=%s, want 401 invalid_api_key", rec.Code, rec.Body.String())
	}

	// /api/invoke is a POST covered by the global CSRF middleware. A bearer
	// key is exempt (no cookie), and the request reaches the invoke handler
	// instead of stopping at the gate or at CSRF.
	rec = gateRequest(env, http.MethodPost, "/api/invoke",
		map[string]string{"Authorization": "Bearer pk_valid"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("pk_valid /api/invoke = %d body=%s, want the handler's 500 (invoke is not wired)",
			rec.Code, rec.Body.String())
	}
}

func TestGateAPIKeyDoesNotOpenHTMLOrHealth(t *testing.T) {
	env := gateAPIKeyEnv(t)

	// A print key on "/" is still a browser navigation target: the gate wins.
	rec := gateRequest(env, http.MethodGet, "/",
		map[string]string{"Authorization": "Bearer pk_valid", "Accept": "text/html"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("pk_valid / = %d, want gate 404", rec.Code)
	}
	if env.spaHi {
		t.Fatal("SPA was served to a bearer key without a gate cookie")
	}

	// /healthz remains outside the gate and needs no credential.
	if rec := env.do(t, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200", rec.Code)
	}
}
