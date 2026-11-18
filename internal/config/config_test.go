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

func TestLoadParsesEntrance(t *testing.T) {
	path := writeTemp(t, `
data_dir: /srv/saopanel
http:
  port: 28471
  path: "AbCdEfGhJk"
security:
  enabled: false
  gate_ttl: 7d
  path_epoch: 4
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Port != 28471 || cfg.HTTP.Path != "AbCdEfGhJk" {
		t.Fatalf("http = %+v", cfg.HTTP)
	}
	if cfg.Security.Enabled == nil || *cfg.Security.Enabled {
		t.Fatalf("enabled = %v, want explicit false", cfg.Security.Enabled)
	}
	if cfg.Security.GateTTL != "7d" || cfg.Security.PathEpoch != 4 {
		t.Fatalf("security = %+v", cfg.Security)
	}
}

func TestLoadRejectsNegativeEpoch(t *testing.T) {
	path := writeTemp(t, "security:\n  path_epoch: -1\n")
	if _, err := Load(path); err == nil {
		t.Fatal("negative path_epoch must fail")
	}
}

func TestEntranceEnv(t *testing.T) {
	path := writeTemp(t, "http:\n  path: \"FromFile\"\n")
	t.Setenv("SAOPANEL_ENTRANCE_PATH", "FromEnv")
	t.Setenv("SAOPANEL_ENTRANCE_TTL", "1h")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Path != "FromEnv" || cfg.Security.GateTTL != "1h" {
		t.Fatalf("env did not win: %+v", cfg)
	}
	if cfg.Security.Enabled != nil {
		t.Fatalf("SAOPANEL_ENTRANCE was not set, enabled must stay nil: %v", cfg.Security.Enabled)
	}

	t.Setenv("SAOPANEL_ENTRANCE", "off")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Security.Enabled == nil || *cfg.Security.Enabled {
		t.Fatal("SAOPANEL_ENTRANCE=off did not disable the gate")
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

// TestEnvOverridesFile pins the 06 §2 contract that the compose file relies on:
// the environment wins over the baked-in config file.
func TestEnvOverridesFile(t *testing.T) {
	path := writeTemp(t, "data_dir: /srv/a\nlisten: 127.0.0.1:9000\n")
	t.Setenv("SAOPANEL_DATA", "/srv/b")
	t.Setenv("SAOPANEL_LISTEN", ":8080")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DataDir != "/srv/b" || cfg.Listen != ":8080" {
		t.Fatalf("env did not win: %+v", cfg)
	}
	if cfg.LogLevel != "" {
		t.Fatalf("untouched key changed: %q", cfg.LogLevel)
	}
}

// An exported empty variable must not override anything: `SAOPANEL_LISTEN=`
// would otherwise blank the address and make the panel unreachable.
func TestEmptyEnvIsIgnored(t *testing.T) {
	t.Setenv("SAOPANEL_LISTEN", "  ")
	cfg, err := Load(writeTemp(t, "listen: :8080\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Listen != ":8080" {
		t.Fatalf("listen = %q, want the file value", cfg.Listen)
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
