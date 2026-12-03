package config

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const settingsSeed = `# top comment
data_dir: /srv/saopanel
log_level: warn
future_key: keep-me
http:
  port: 9000
  extra: untouched
security:
  # keep the allowlist note
  allowed_ips: []
  trusted_proxies: []
  require_2fa_on_public: false
  entrance:
    path: "abcd"
panel_tls:
  enabled: false
  listen: ":8443"
  cert_file: ""
  key_file: ""
  self_signed: true
docker:
  enabled: false
  allowed_containers: []
  allow_all_containers: false
`

const settingsSeedKnown = `# top comment
data_dir: /srv/saopanel
log_level: info
http:
  port: 8080
security:
  entrance:
    path: "abcd"
panel_tls:
  enabled: false
  listen: ":8443"
  cert_file: ""
  key_file: ""
  self_signed: true
docker:
  enabled: false
  allowed_containers: []
  allow_all_containers: false
`

func TestReadPanelSettingsDefaults(t *testing.T) {
	path := writeTemp(t, "")
	got, err := ReadPanelSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.LogLevel != "info" || got.HTTPPort != DefaultHTTPPort {
		t.Fatalf("defaults = %+v", got)
	}
	if len(got.AllowedIPs) != 0 {
		t.Fatalf("allowed_ips = %#v", got.AllowedIPs)
	}
	if len(got.TrustedProxies) != 2 || got.TrustedProxies[0] != "127.0.0.1/32" {
		t.Fatalf("trusted_proxies default = %#v", got.TrustedProxies)
	}
	if got.RequireTFAOnPublic {
		t.Fatalf("2FA must be optional by default: %+v", got)
	}
	if !got.PanelTLS.SelfSigned {
		t.Fatalf("TLS default missing: %+v", got)
	}
}

func TestSavePanelSettingsPreservesCommentsAndUnknownKeys(t *testing.T) {
	path := writeTemp(t, settingsSeed)
	err := SavePanelSettings(path, PanelSettingsUpdate{
		LogLevel:           "debug",
		HTTPPort:           18080,
		AllowedIPs:         []string{"203.0.113.0/24", "2001:db8::1"},
		TrustedProxies:     []string{"127.0.0.1/32"},
		RequireTFAOnPublic: true,
		PanelTLS: PanelTLSSettings{
			Enabled:    true,
			Listen:     ":9443",
			SelfSigned: false,
			CertFile:   "/etc/ssl/panel.crt",
			KeyFile:    "/etc/ssl/panel.key",
		},
		Docker: DockerSettings{
			Enabled:            true,
			AllowedContainers:  []string{"web-*", "db"},
			AllowAllContainers: false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"# top comment", "future_key: keep-me", "extra: untouched", "# keep the allowlist note"} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved file lost %q:\n%s", want, text)
		}
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("saved file does not decode: %v\n%s", err, text)
	}
	if cfg.LogLevel != "debug" || cfg.HTTP.Port != 18080 {
		t.Fatalf("basic fields = %q/%d", cfg.LogLevel, cfg.HTTP.Port)
	}
	if cfg.DataDir != "/srv/saopanel" || cfg.Security.Entrance.Path != "abcd" {
		t.Fatalf("unrelated fields changed: data_dir=%q entrance=%q", cfg.DataDir, cfg.Security.Entrance.Path)
	}
	if len(cfg.Security.AllowedIPs) != 2 || cfg.Security.AllowedIPs[0] != "203.0.113.0/24" ||
		cfg.Security.AllowedIPs[1] != "2001:db8::1/128" {
		t.Fatalf("allowed_ips = %#v", cfg.Security.AllowedIPs)
	}
	if !cfg.RequireTFAOnPublic() || !cfg.PanelTLS.Enabled ||
		cfg.PanelTLS.SelfSigned == nil || *cfg.PanelTLS.SelfSigned ||
		cfg.PanelTLS.CertFile != "/etc/ssl/panel.crt" {
		t.Fatalf("security fields = %+v", cfg)
	}
	if !cfg.Docker.Enabled || cfg.Docker.AllowAllContainers ||
		len(cfg.Docker.AllowedContainers) != 2 {
		t.Fatalf("docker = %+v", cfg.Docker)
	}
}

func TestSavePanelSettingsRejectsInvalidWithoutWriting(t *testing.T) {
	path := writeTemp(t, settingsSeed)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = SavePanelSettings(path, PanelSettingsUpdate{
		LogLevel:           "debug",
		HTTPPort:           18080,
		AllowedIPs:         []string{"not-an-ip"},
		TrustedProxies:     []string{"127.0.0.1/32"},
		RequireTFAOnPublic: true,
		PanelTLS:           PanelTLSSettings{Listen: ":9443", SelfSigned: true},
		Docker:             DockerSettings{AllowedContainers: []string{}},
	})
	if err == nil {
		t.Fatal("invalid allowed_ips was accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("invalid save modified the file")
	}
}

func TestSavePanelSettingsExplicitEmptyProxyList(t *testing.T) {
	path := writeTemp(t, settingsSeedKnown)
	if err := SavePanelSettings(path, PanelSettingsUpdate{
		LogLevel:           "info",
		HTTPPort:           8080,
		AllowedIPs:         []string{},
		TrustedProxies:     []string{},
		RequireTFAOnPublic: false,
		PanelTLS:           PanelTLSSettings{Listen: ":8443", SelfSigned: true},
		Docker:             DockerSettings{AllowedContainers: []string{}},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.TrustedProxies == nil || len(cfg.Security.TrustedProxies) != 0 {
		t.Fatalf("explicit empty trusted_proxies = %#v", cfg.Security.TrustedProxies)
	}
	policy, err := NewNetworkPolicy(cfg.Security.AllowedIPs, cfg.Security.TrustedProxies)
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.ClientIP("127.0.0.1:5000", []string{"203.0.113.7"}); got != "127.0.0.1" {
		t.Fatalf("trusted a proxy header after saving an empty list: %q", got)
	}
}
