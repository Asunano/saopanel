package config

import "testing"

// P8-5 panel client identity: all three files together, or none. A half
// configured client must not be mistaken for "off" and leave an operator
// believing the mTLS path works.
func TestNodesMTLSAllOrNothing(t *testing.T) {
	valid := `
nodes:
  mtls:
    cert_file: /etc/saopanel/panel.crt
    key_file: /etc/saopanel/panel.key
    ca_file: /etc/saopanel/agent-ca.crt
`
	cfg, err := Load(writeTemp(t, valid))
	if err != nil {
		t.Fatalf("load mTLS client: %v", err)
	}
	if !cfg.Nodes.MTLS.Configured() {
		t.Fatal("nodes.mtls is not configured")
	}
	if cfg.Nodes.MTLS.CertFile != "/etc/saopanel/panel.crt" {
		t.Fatalf("cert_file = %q", cfg.Nodes.MTLS.CertFile)
	}

	for name, body := range map[string]string{
		"cert only": "nodes:\n  mtls:\n    cert_file: /x\n",
		"key only":  "nodes:\n  mtls:\n    key_file: /x\n",
		"ca only":   "nodes:\n  mtls:\n    ca_file: /x\n",
		"cert+key":  "nodes:\n  mtls:\n    cert_file: /x\n    key_file: /y\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, body)); err == nil {
				t.Fatal("partial nodes.mtls must fail the load")
			}
		})
	}
}

func TestNodesMTLSAbsentIsDisabled(t *testing.T) {
	cfg, err := Load(writeTemp(t, "panel:\n  id: p1\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Nodes.MTLS.Configured() {
		t.Fatal("an absent nodes.mtls block must be disabled")
	}
	if err := cfg.Nodes.MTLS.Validate(); err != nil {
		t.Fatalf("absent nodes.mtls must validate: %v", err)
	}
}

func TestNodesMTLSEnvOverrides(t *testing.T) {
	t.Setenv("SAOPANEL_NODE_MTLS_CERT_FILE", "/env/panel.crt")
	t.Setenv("SAOPANEL_NODE_MTLS_KEY_FILE", "/env/panel.key")
	t.Setenv("SAOPANEL_NODE_MTLS_CA_FILE", "/env/agent-ca.crt")
	cfg, err := Load(writeTemp(t, "panel:\n  id: p1\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Nodes.MTLS.CertFile != "/env/panel.crt" ||
		cfg.Nodes.MTLS.KeyFile != "/env/panel.key" ||
		cfg.Nodes.MTLS.CAFile != "/env/agent-ca.crt" {
		t.Fatalf("env override = %+v", cfg.Nodes.MTLS)
	}
}
