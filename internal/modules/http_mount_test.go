package modules_test

// Regression for the M1-B acceptance run: chi Mount only rewrites the path
// for chi sub-routers, so a module's plain http.ServeMux kept seeing the full
// path and answered 404 on its own patterns ("POST /upload"). The fix strips
// the mount prefix; this test pins the contract — a registered module's HTTP
// endpoints must answer anything but 404. Mounted-but-unwired answers 503/500;
// that is the module honestly reporting it has no policy, not a missing mount.

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/api"
	"saopanel/internal/core/registry"
	"saopanel/internal/modules"
)

func TestModuleHTTPEndpointsAreMounted(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := registry.New()
	deps := modules.Deps{}
	if err := modules.Register(reg, deps); err != nil {
		t.Fatalf("register modules: %v", err)
	}
	if got := len(reg.HTTPHandlers()); got != 6 {
		t.Fatalf("HTTPHandlers = %d entries, want 6 (ai, terminal, security, settings, docker, monitor)", got)
	}

	h := api.New(api.Options{
		Logger:  log,
		Version: "test",
		Commit:  "test",
		DevMode: true,
		Modules: reg,
	})

	for _, c := range moduleMountCases() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code == http.StatusNotFound {
			t.Errorf("%s %s -> 404; module HTTP mount was skipped", c.method, c.path)
			continue
		}
		t.Logf("%s %s -> %d (mounted)", c.method, c.path, rec.Code)
	}
}

func moduleMountCases() []struct{ method, path string } {
	return []struct{ method, path string }{
		// The AI module's chat endpoint must be mounted too; without a provider
		// it answers 503 provider_not_configured, which is not a 404.
		{http.MethodPost, "/api/ai/chat"},
		// The security center without an admin role still answers 403, which
		// proves the module handler is mounted.
		{http.MethodGet, "/api/security/ports"},
		// The terminal ticket endpoint is mounted even before an admin session
		// is injected; 403 proves the mount, 404 would mean it was skipped.
		{http.MethodPost, "/api/terminal/sessions"},
		// Settings is admin-only: the mount is proven by the module's 403.
		{http.MethodGet, "/api/settings/panel"},
		// The host service/process page is agent-owned since P7-3; the panel
		// module is gone and the page calls /api/v1 (see panelnav parity).
		{http.MethodGet, "/api/monitor/overview"},
	}
}
