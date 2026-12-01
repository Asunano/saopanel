package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/gate"
)

func TestEntranceSettingsAPI(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true
	jar := map[string]string{auth.SessionCookie: "sess-admin", gate.Cookie: env.gate.Token()}

	rec := env.do(t, http.MethodGet, "/api/security/entrance", jar, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `"token"`) {
		t.Fatalf("settings leak a token: %s", body)
	}
	if !strings.Contains(body, `"gate_ttl_sec":86400`) {
		t.Fatalf("default gate ttl missing: %s", body)
	}

	if rec := env.doJSON(t, http.MethodPut, "/api/security/entrance", `{"gate_ttl":"1m"}`, jar); rec.Code != http.StatusOK {
		t.Fatalf("PUT ttl = %d (%s)", rec.Code, rec.Body.String())
	}
	if env.gate.TTL() != time.Minute {
		t.Fatalf("ttl = %v, want 1m", env.gate.TTL())
	}
	if rec := env.doJSON(t, http.MethodPut, "/api/security/entrance", `{"gate_ttl":"eternity"}`, jar); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad ttl = %d, want 422", rec.Code)
	}
}

func TestEntranceResetAPI(t *testing.T) {
	env := newGateEnv(t, true)
	env.auth.sessions["sess-admin"] = true
	jar := map[string]string{auth.SessionCookie: "sess-admin", gate.Cookie: env.gate.Token()}

	rec := env.do(t, http.MethodPost, "/api/security/entrance/reset", jar, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), env.gate.Path()) {
		t.Fatalf("reset body does not carry the new path: %s", rec.Body.String())
	}
	if fresh := cookieValue(rec.Result().Cookies(), gate.Cookie); fresh == "" || !env.gate.Valid(fresh) {
		t.Fatal("reset did not issue a cookie for the new epoch")
	}
}

// doJSON posts a raw JSON body with the given cookies.
func (e *gateTestEnv) doJSON(t *testing.T, method, target, body string, cookies map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		addTestCSRF(req)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}
