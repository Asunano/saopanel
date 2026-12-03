package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
security:
  entrance:
    enabled: false
    path: "AbCdEfGhJk"
    gate_ttl: 7d
    path_epoch: 4
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Port != 28471 {
		t.Fatalf("http = %+v", cfg.HTTP)
	}
	e := cfg.Security.Entrance
	if e.Enabled == nil || *e.Enabled {
		t.Fatalf("enabled = %v, want explicit false", e.Enabled)
	}
	if e.Path != "AbCdEfGhJk" || e.GateTTL != "7d" || e.PathEpoch != 4 {
		t.Fatalf("entrance = %+v", e)
	}
}

// TestLoadLegacyEntranceKeys is the upgrade path: a config written by M0-6b
// must keep its entrance until the next write migrates it.
func TestLoadLegacyEntranceKeys(t *testing.T) {
	path := writeTemp(t, `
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
	e := cfg.Security.Entrance
	if e.Path != "AbCdEfGhJk" || e.GateTTL != "7d" || e.PathEpoch != 4 {
		t.Fatalf("legacy keys not migrated: %+v", e)
	}
	if e.Enabled == nil || *e.Enabled {
		t.Fatalf("legacy enabled = %v, want false", e.Enabled)
	}
	if !cfg.HasLegacyEntrance() {
		t.Fatal("HasLegacyEntrance must report the old spelling")
	}
}

// The new key wins over the legacy one when both are present.
func TestLoadNewEntranceKeyWins(t *testing.T) {
	path := writeTemp(t, `
http:
  path: "LegacyPath"
security:
  entrance:
    path: "NewPathAbc"
  gate_ttl: 1h
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.Security.Entrance.Path; got != "NewPathAbc" {
		t.Fatalf("path = %q, want the security.entrance value", got)
	}
}

func TestLoadRejectsNegativeEpoch(t *testing.T) {
	path := writeTemp(t, "security:\n  entrance:\n    path_epoch: -1\n")
	if _, err := Load(path); err == nil {
		t.Fatal("negative path_epoch must fail")
	}
}

func TestRequireTFAOnPublicDefaultsOptional(t *testing.T) {
	cfg, err := Load(writeTemp(t, ""))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.RequireTFAOnPublic() {
		t.Fatal("missing key must default the public-bind 2FA policy off")
	}

	cfg, err = Load(writeTemp(t, "security:\n  require_2fa_on_public: true\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.RequireTFAOnPublic() {
		t.Fatal("explicit true was ignored")
	}

	t.Setenv("SAOPANEL_REQUIRE_2FA_ON_PUBLIC", "off")
	cfg, err = Load(writeTemp(t, "security:\n  require_2fa_on_public: true\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.RequireTFAOnPublic() {
		t.Fatal("environment override was ignored")
	}
}

func TestLoginLockMinutes(t *testing.T) {
	cfg, err := Load(writeTemp(t, ""))
	if err != nil {
		t.Fatalf("load default: %v", err)
	}
	if got := cfg.LoginLockDuration(); got != 5*time.Minute {
		t.Fatalf("default lock = %v, want 5m", got)
	}

	cfg, err = Load(writeTemp(t, "security:\n  login_lock_minutes: 12\n"))
	if err != nil {
		t.Fatalf("load 12: %v", err)
	}
	if got := cfg.LoginLockDuration(); got != 12*time.Minute {
		t.Fatalf("configured lock = %v, want 12m", got)
	}

	for _, bad := range []string{"-1", "61"} {
		path := writeTemp(t, "security:\n  login_lock_minutes: "+bad+"\n")
		if _, err := Load(path); err == nil {
			t.Fatalf("login_lock_minutes=%s must fail", bad)
		}
	}
}

func TestEntranceEnv(t *testing.T) {
	path := writeTemp(t, "security:\n  entrance:\n    path: \"FromFile\"\n")
	t.Setenv("SAOPANEL_ENTRANCE_PATH", "FromEnv")
	t.Setenv("SAOPANEL_ENTRANCE_TTL", "1h")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Security.Entrance.Path != "FromEnv" || cfg.Security.Entrance.GateTTL != "1h" {
		t.Fatalf("env did not win: %+v", cfg.Security.Entrance)
	}
	if cfg.Security.Entrance.Enabled != nil {
		t.Fatalf("SAOPANEL_ENTRANCE was not set, enabled must stay nil: %v", cfg.Security.Entrance.Enabled)
	}

	t.Setenv("SAOPANEL_ENTRANCE", "off")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if e := cfg.Security.Entrance; e.Enabled == nil || *e.Enabled {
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
	// SAOPANEL_ROOT is the documented name; when both are set it wins, because a
	// deployment that migrated its unit to -root should not be silently overridden
	// by an old SAOPANEL_DATA left in the environment.
	t.Setenv("SAOPANEL_ROOT", "/srv/c")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DataDir != "/srv/c" {
		t.Fatalf("SAOPANEL_ROOT lost to SAOPANEL_DATA: %q", cfg.DataDir)
	}
	if cfg.LogLevel != "" {
		t.Fatalf("untouched key changed: %q", cfg.LogLevel)
	}
}

func TestACMEAndSiteTestEnv(t *testing.T) {
	path := writeTemp(t, `
security:
  acme:
    email: "file@example.com"
    directory: "https://acme.example/dir"
site:
  http_port: 80
  tls_port: 443
`)
	t.Setenv("SAOPANEL_ACME_EMAIL", "env@example.com")
	t.Setenv("SAOPANEL_ACME_DIRECTORY", "https://127.0.0.1:14000/dir")
	t.Setenv("SAOPANEL_SITE_HTTP_PORT", "5002")
	t.Setenv("SAOPANEL_SITE_TLS_PORT", "8443")
	t.Setenv("SAOPANEL_SITE_ACME_ROOT", "/tmp/acme")
	t.Setenv("SAOPANEL_SITE_CERT_DIR", "/tmp/certs")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Security.ACME.Email != "env@example.com" {
		t.Fatalf("acme email = %q", cfg.Security.ACME.Email)
	}
	if cfg.Security.ACME.Directory != "https://127.0.0.1:14000/dir" {
		t.Fatalf("acme directory = %q", cfg.Security.ACME.Directory)
	}
	if cfg.Site.HTTPPort != 5002 || cfg.Site.TLSPort != 8443 {
		t.Fatalf("ports = %d/%d", cfg.Site.HTTPPort, cfg.Site.TLSPort)
	}
	if cfg.Site.AcmeRoot != "/tmp/acme" || cfg.Site.CertDir != "/tmp/certs" {
		t.Fatalf("paths = %q/%q", cfg.Site.AcmeRoot, cfg.Site.CertDir)
	}

	t.Setenv("SAOPANEL_SITE_HTTP_PORT", "not-a-port")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("load with bad port: %v", err)
	}
	if cfg.Site.HTTPPort != 80 {
		t.Fatalf("a bad env port changed the value: %d", cfg.Site.HTTPPort)
	}
}

func TestDatabaseSQLiteAllowDirs(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
database:
  sqlite_allow_dirs:
    - " /srv/db "
    - ""
    - "/var/lib/example"
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.Database.SQLiteAllowDirs) != 2 {
		t.Fatalf("allow dirs = %#v", cfg.Database.SQLiteAllowDirs)
	}
	if cfg.Database.SQLiteAllowDirs[0] != "/srv/db" || cfg.Database.SQLiteAllowDirs[1] != "/var/lib/example" {
		t.Fatalf("allow dirs = %#v", cfg.Database.SQLiteAllowDirs)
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

// ai.enabled is the optional layer's switch (08 §6 ⑥). Absent means on; the
// explicit false must reach the module set, because "off" is only real if the
// module stops registering anything.
func TestAIEnabledDefaultsOnAndFoldsIntoDisabled(t *testing.T) {
	cfg, err := Load(writeTemp(t, "data_dir: /srv/saopanel\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.AIEnabled() {
		t.Fatal("ai must default to enabled")
	}
	if got := cfg.DisabledModuleList(); len(got) != 0 {
		t.Fatalf("disabled = %v, want none", got)
	}

	off, err := Load(writeTemp(t, "ai:\n  enabled: false\ndisabled_modules: [\"site\"]\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if off.AIEnabled() {
		t.Fatal("ai.enabled=false must turn the switch off")
	}
	got := off.DisabledModuleList()
	if len(got) != 2 || got[0] != "site" || got[1] != "ai" {
		t.Fatalf("disabled = %v, want [site ai]", got)
	}
	// The list is a copy: appending to it must not corrupt the config.
	got = append(got, "docker")
	if len(off.DisabledModules) != 1 {
		t.Fatalf("DisabledModuleList leaked its backing array: %v", off.DisabledModules)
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
