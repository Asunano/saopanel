package config

import "testing"

func TestLoadPanelTLS(t *testing.T) {
	path := writeTemp(t, `
panel_tls:
  enabled: true
  listen: "127.0.0.1:9443"
  cert_file: "/srv/tls/panel.crt"
  key_file: "/srv/tls/panel.key"
  self_signed: false
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	tls := cfg.PanelTLS
	if !tls.Enabled || tls.Listen != "127.0.0.1:9443" {
		t.Fatalf("panel_tls = %+v", tls)
	}
	if tls.CertFile != "/srv/tls/panel.crt" || tls.KeyFile != "/srv/tls/panel.key" {
		t.Fatalf("cert pair = %q/%q", tls.CertFile, tls.KeyFile)
	}
	if tls.SelfSigned == nil || *tls.SelfSigned || tls.SelfSignedEnabled() {
		t.Fatalf("self_signed = %v, want explicit false", tls.SelfSigned)
	}
}

func TestPanelTLSSelfSignedDefaultsOn(t *testing.T) {
	cfg, err := Load(writeTemp(t, "panel_tls:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PanelTLS.SelfSigned != nil {
		t.Fatalf("self_signed must stay absent in the file: %v", cfg.PanelTLS.SelfSigned)
	}
	if !cfg.PanelTLS.SelfSignedEnabled() {
		t.Fatal("self-signed fallback must default on")
	}
}

func TestPanelTLSRejectsHalfCertificatePair(t *testing.T) {
	_, err := Load(writeTemp(t, `
panel_tls:
  enabled: true
  cert_file: "/srv/tls/panel.crt"
`))
	if err == nil {
		t.Fatal("cert_file without key_file must fail")
	}
}

func TestPanelTLSEnvOverrides(t *testing.T) {
	path := writeTemp(t, "panel_tls:\n  enabled: false\n")
	t.Setenv("SAOPANEL_PANEL_TLS_ENABLED", "true")
	t.Setenv("SAOPANEL_PANEL_TLS_LISTEN", ":9443")
	t.Setenv("SAOPANEL_PANEL_TLS_CERT_FILE", "/srv/env/panel.crt")
	t.Setenv("SAOPANEL_PANEL_TLS_KEY_FILE", "/srv/env/panel.key")
	t.Setenv("SAOPANEL_PANEL_TLS_SELF_SIGNED", "false")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.PanelTLS.Enabled || cfg.PanelTLS.Listen != ":9443" {
		t.Fatalf("panel_tls = %+v", cfg.PanelTLS)
	}
	if cfg.PanelTLS.CertFile != "/srv/env/panel.crt" || cfg.PanelTLS.KeyFile != "/srv/env/panel.key" {
		t.Fatalf("env cert pair = %q/%q", cfg.PanelTLS.CertFile, cfg.PanelTLS.KeyFile)
	}
	if cfg.PanelTLS.SelfSigned == nil || *cfg.PanelTLS.SelfSigned {
		t.Fatalf("env self_signed = %v, want false", cfg.PanelTLS.SelfSigned)
	}
}
