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
	"saopanel/internal/modules/file"
	"saopanel/internal/modules/logs"
)

func TestModuleHTTPEndpointsAreMounted(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := registry.New()
	deps := modules.Deps{
		File: file.Deps{DataDir: t.TempDir(), Logger: log},
		Logs: logs.Deps{Logger: log},
	}
	if err := modules.Register(reg, deps); err != nil {
		t.Fatalf("register modules: %v", err)
	}
	if got := len(reg.HTTPHandlers()); got != 15 {
		t.Fatalf("HTTPHandlers = %d entries, want 15 (file, logs, ai, appstore, cron, site, database, redis, takeover, terminal, security, settings, docker, system, monitor)", got)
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
		{http.MethodPost, "/api/file/upload?path=/tmp/x.txt"},
		{http.MethodGet, "/api/file/download?path=/tmp/x.txt"},
		{http.MethodGet, "/api/logs/sources"},
		{http.MethodGet, "/api/logs/tail"},
		// The AI module's chat endpoint must be mounted too; without a provider
		// it answers 503 provider_not_configured, which is not a 404.
		{http.MethodPost, "/api/ai/chat"},
		{http.MethodGet, "/api/appstore/apps"},
		// A site module built without a table answers 503/500, which is it
		// reporting its own wiring - not a missing mount.
		{http.MethodGet, "/api/site/sites"},
		// The database module without a store answers 503, not 404.
		{http.MethodGet, "/api/database/databases"},
		// Redis is admin-only: no role here still answers 403, proving the
		// module handler and the /api/redis mount are present.
		{http.MethodGet, "/api/redis/status"},
		{http.MethodGet, "/api/redis/backups"},
		// The takeover module's admin-only API must be mounted alongside its
		// page.
		{http.MethodGet, "/api/takeover/runtimes"},
		// The security center without an admin role still answers 403, which
		// proves the module handler is mounted.
		{http.MethodGet, "/api/security/ports"},
		// The terminal ticket endpoint is mounted even before an admin session
		// is injected; 403 proves the mount, 404 would mean it was skipped.
		{http.MethodPost, "/api/terminal/sessions"},
		// Settings is admin-only: the mount is proven by the module's 403.
		{http.MethodGet, "/api/settings/panel"},
		// WP1 mounts host service/process management and durable monitoring.
		{http.MethodGet, "/api/system/services"},
		{http.MethodGet, "/api/monitor/overview"},
	}
}

// The sidebar is built from the registry's menu roster: a module page needs
// both the API mount and a non-empty component, otherwise ModuleView mounts
// an empty placeholder.
func TestTakeoverPageRouteAndComponent(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := registry.New()
	deps := modules.Deps{
		File: file.Deps{DataDir: t.TempDir(), Logger: log},
		Logs: logs.Deps{Logger: log},
	}
	if err := modules.Register(reg, deps); err != nil {
		t.Fatalf("register modules: %v", err)
	}
	var menu *registry.Menu
	for _, item := range reg.AllMenus() {
		if item.Name == "takeover" {
			copied := item
			menu = &copied
		}
	}
	if menu == nil {
		t.Fatal("takeover is not registered")
	}
	if menu.Path != "/takeover" || menu.Component != "takeover" {
		t.Fatalf("takeover menu = %+v, want path /takeover and component takeover", menu)
	}
	m, ok := reg.Get("takeover")
	if !ok {
		t.Fatal("takeover module not found")
	}
	provider, ok := m.(registry.RoutesProvider)
	if !ok {
		t.Fatal("takeover does not provide routes")
	}
	routes := provider.Routes()
	if len(routes) != 1 || routes[0].Path != "/takeover" || routes[0].Component != "takeover" {
		t.Fatalf("takeover routes = %+v", routes)
	}
}
