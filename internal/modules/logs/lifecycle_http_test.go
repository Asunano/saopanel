package logs

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/config"
	"saopanel/internal/loglife"
)

func TestMaintenanceEndpointsReportUnavailable(t *testing.T) {
	m := New(Deps{})
	for _, c := range []struct {
		method, path string
	}{
		{http.MethodGet, "/lifecycle"},
		{http.MethodPut, "/lifecycle"},
		{http.MethodPost, "/lifecycle/run"},
		{http.MethodGet, "/audit"},
		{http.MethodGet, "/panel-backups"},
		{http.MethodPost, "/panel-backups/run"},
		{http.MethodGet, "/panel-backups/download?name=panel-x.db"},
	} {
		rec := httptest.NewRecorder()
		adminHandler(m).ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s = %d, want 503", c.method, c.path, rec.Code)
		}
	}
}

func TestLifecyclePutPersistsAndRunRotates(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "panel.yaml")
	if err := os.WriteFile(cfgPath, []byte("log_level: info\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dir, "log")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	policy := config.LogLifecycleSettings{
		Enabled: true, Dirs: []string{logDir}, MaxSizeMB: 1,
		MaxAgeDays: 7, KeepFiles: 3, Compress: false, Schedule: "daily",
	}
	mgr, err := loglife.New(loglife.Options{
		Policy: policy, AllowedRoots: []string{logDir}, ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{})
	m.SetLifecycle(mgr)

	body, _ := json.Marshal(map[string]any{
		"enabled": true, "dirs": []string{logDir}, "max_size_mb": 1,
		"max_age_days": 7, "keep_files": 3, "compress": false, "schedule": "hourly",
	})
	rec := httptest.NewRecorder()
	adminHandler(m).ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/lifecycle", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	if got := mgr.Policy().Schedule; got != "hourly" {
		t.Fatalf("schedule = %q", got)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Contains(raw, []byte("log_lifecycle:")) {
		t.Fatalf("panel.yaml was not updated: %s (%v)", raw, err)
	}

	if err := os.WriteFile(filepath.Join(logDir, "app.log"), bytes.Repeat([]byte("x"), 1<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	adminHandler(m).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/lifecycle/run", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("run = %d: %s", rec.Code, rec.Body.String())
	}
	matches, _ := filepath.Glob(filepath.Join(logDir, "app.log.*"))
	if len(matches) != 1 {
		t.Fatalf("archives = %v", matches)
	}
}
