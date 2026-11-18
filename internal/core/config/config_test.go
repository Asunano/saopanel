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
data_dir:"/srv/saopanel"
listen: 0.0.0.0:9000
log_level: debug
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
}

func TestLoadRejectsUnknownKey(t *testing.T) {
	path := writeTemp(t, "datadir: /tmp\n")
	if _, err := Load(path); err == nil {
		t.Fatal("unknown key must fail")
	}
}

func TestLoadRejectsMalformedLine(t *testing.T) {
	path := writeTemp(t, "this is not a kv pair\n")
	if _, err := Load(path); err == nil {
		t.Fatal("malformed line must fail")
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
