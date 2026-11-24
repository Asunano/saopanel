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
	if got := len(reg.HTTPHandlers()); got != 7 {
		t.Fatalf("HTTPHandlers = %d entries, want 7 (file, logs, ai, appstore, cron, site, database)", got)
	}

	h := api.New(api.Options{
		Logger:  log,
		Version: "test",
		Commit:  "test",
		DevMode: true,
		Modules: reg,
	})

	cases := []struct{ method, path string }{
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
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code == http.StatusNotFound {
			t.Errorf("%s %s -> 404; module HTTP mount was skipped", c.method, c.path)
			continue
		}
		t.Logf("%s %s -> %d (mounted)", c.method, c.path, rec.Code)
	}
}
