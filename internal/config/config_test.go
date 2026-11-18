package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingFileIsNotAnError(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DataDir != "" || cfg.Listen != "" || cfg.LogLevel != "" {
		t.Fatalf("expected empty config, got %+v", cfg)
	}
}

func TestLoadParsesKeys(t *testing.T) {
	path := writeTemp(t, `
# comment line
data_dir: "/srv/saopanel"
listen: 0.0.0.0:9000
log_level: debug
disabled_modules: ["site", "docker"]
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DataDir != "/srv/saopanel" {
		t.Fatalf("data_dir = %q", cfg.DataDir)
	}
	if cfg.Listen != "0.0.0.0:9000" {
		t.Fatalf("listen = %q", cfg.Listen)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("log_level = %q", cfg.LogLevel)
	}
	if len(cfg.DisabledModules) != 2 || cfg.DisabledModules[0] != "site" {
		t.Fatalf("disabled_modules = %v", cfg.DisabledModules)
	}
}

func TestLoadRejectsUnknownKey(t *testing.T) {
	path := writeTemp(t, "datadir: /tmp\n")
	if _, err := Load(path); err == nil {
		t.Fatal("unknown key must fail")
	}
}

func TestLoadRejectsMalformedYAML(t *testing.T) {
	path := writeTemp(t, "data_dir: [unclosed\n")
	if _, err := Load(path); err == nil {
		t.Fatal("malformed yaml must fail")
	}
}

func TestLoadEmptyFile(t *testing.T) {
	cfg, err := Load(writeTemp(t, "---\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DataDir != "" {
		t.Fatalf("expected empty config, got %+v", cfg)
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
