package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
)

func testModule(t *testing.T) *Module {
	t.Helper()
	return New(Deps{
		ProcRoot: t.TempDir(), SSHConfigDir: t.TempDir(),
		FirewallRoot: t.TempDir(), DataDir: t.TempDir(),
		PanelListen: "127.0.0.1:8080",
		Now:         func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
}

func adminRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	ctx := approval.WithRole(req.Context(), "admin")
	return req.WithContext(ctx)
}

func TestSecurityHTTPRequiresAdmin(t *testing.T) {
	m := testModule(t)
	for _, path := range []string{"/ports", "/ssh/audit", "/baseline", "/firewall/status"} {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), CodeAdminRequired) {
			t.Fatalf("%s body = %s", path, rec.Body.String())
		}
	}
}

func TestSecurityHTTPEndpointsForAdmin(t *testing.T) {
	m := testModule(t)
	cases := []struct {
		path string
		key  string
	}{
		{"/ports", "listeners"},
		{"/ssh/audit", "checks"},
		{"/baseline", "findings"},
		{"/firewall/status", "backends"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet, c.path))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body = %s", c.path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q", c.path, got)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode: %v", c.path, err)
		}
		if _, ok := body[c.key]; !ok {
			t.Fatalf("%s missing %q: %+v", c.path, c.key, body)
		}
	}
}

func TestToolGateRequiresAdminAndEnabledModule(t *testing.T) {
	m := testModule(t)
	if _, err := m.toolPorts(context.Background(), nil); err != nil {
		t.Fatalf("AI tool call (empty role) must be allowed: %v", err)
	}
	viewer := approval.WithRole(context.Background(), "viewer")
	if _, err := m.toolPorts(viewer, nil); codeOf(err) != CodeAdminRequired {
		t.Fatalf("viewer tool call error = %v", err)
	}
	admin := approval.WithRole(context.Background(), "admin")
	if _, err := m.toolPorts(admin, nil); err != nil {
		t.Fatalf("admin tool call: %v", err)
	}
}

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	if coded, ok := err.(interface{ Code() string }); ok {
		return coded.Code()
	}
	return ""
}
