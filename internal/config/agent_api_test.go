package config

import (
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/paths"
)

// The agent HTTP listener defaults and its loopback-only rule (plan 13 P1-2).
// These tests are the executable form of docs/design/agent-api.md §2.5.

func TestAgentAPIDefaultsWhenAbsent(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	api := cfg.Agent.API
	if !api.IsEnabled() {
		t.Fatal("an absent agent.api block must leave the listener enabled")
	}
	if got := api.ResolvedListen(); got != "127.0.0.1:7443" {
		t.Fatalf("listen = %q, want 127.0.0.1:7443", got)
	}
	if got := api.ResolvedTokenFile(); got != paths.AgentAPIToken() {
		t.Fatalf("token_file = %q, want %q", got, paths.AgentAPIToken())
	}
}

func TestAgentAPIParsesExplicitValues(t *testing.T) {
	path := writeTemp(t, `
data_dir: /srv/saopanel
agent:
  api:
    enabled: false
    listen: "127.0.0.1:17443"
    token_file: /run/saopanel/api.token
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	api := cfg.Agent.API
	if api.IsEnabled() {
		t.Fatal("enabled: false must disable the listener")
	}
	if got := api.ResolvedListen(); got != "127.0.0.1:17443" {
		t.Fatalf("listen = %q", got)
	}
	if got := api.ResolvedTokenFile(); got != "/run/saopanel/api.token" {
		t.Fatalf("token_file = %q", got)
	}
}

func TestAgentAPIEnabledDefaultsOn(t *testing.T) {
	// An empty block is "on with defaults": the pointer exists so an operator
	// can turn it off, not so every file has to spell the obvious out.
	cfg, err := Load(writeTemp(t, "agent:\n  api: {}\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Agent.API.IsEnabled() {
		t.Fatal("agent.api: {} must stay enabled")
	}
}

func TestAgentAPIRejectsNonLoopback(t *testing.T) {
	// P1 has no TLS; a routable listen address is refused instead of exposing an
	// unauthenticated-until-proven-clear-text root surface (§2.5).
	for _, addr := range []string{
		"0.0.0.0:7443", ":7443", "192.168.1.5:7443", "[::]:7443",
		"example.com:7443", "127.0.0.1", "127.0.0.1:", "127.0.0.1:0",
		"127.0.0.1:70000",
	} {
		t.Run(addr, func(t *testing.T) {
			if _, err := Load(writeTemp(t, "agent:\n  api:\n    listen: \""+addr+"\"\n")); err == nil {
				t.Fatalf("listen %q must fail the load", addr)
			}
		})
	}
}

func TestAgentAPIAcceptsLoopback(t *testing.T) {
	for _, addr := range []string{
		"127.0.0.1:7443", "127.0.0.2:1", "[::1]:7443", "localhost:7443", "LOCALHOST:7443",
	} {
		t.Run(addr, func(t *testing.T) {
			if _, err := Load(writeTemp(t, "agent:\n  api:\n    listen: \""+addr+"\"\n")); err != nil {
				t.Fatalf("listen %q: %v", addr, err)
			}
		})
	}
}

func TestAgentAPIListenValidationMessage(t *testing.T) {
	err := ValidateAgentAPIListen("0.0.0.0:7443")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("error should say what is wrong: %v", err)
	}
}

// P8-5: mTLS is the only transport allowed off loopback, and it must be
// configured completely. Nothing here silently rewrites a TLS intent to HTTP.
func TestAgentAPIMTLSParsesAndValidates(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
agent:
  api:
    transport: mtls
    listen: "0.0.0.0:7443"
    advertise: node.example.com:7443
    cert_file: /etc/agent/api.crt
    key_file: /etc/agent/api.key
    client_ca_file: /etc/agent/panel-ca.crt
`))
	if err != nil {
		t.Fatalf("load mtls config: %v", err)
	}
	api := cfg.Agent.API
	if got := api.ResolvedTransport(); got != AgentAPITransportMTLS {
		t.Fatalf("transport = %q, want mtls", got)
	}
	if got := api.ResolvedListen(); got != "0.0.0.0:7443" {
		t.Fatalf("listen = %q", got)
	}
	if got := api.ResolvedAdvertise(); got != "node.example.com:7443" {
		t.Fatalf("advertise = %q", got)
	}
	if api.CertFile != "/etc/agent/api.crt" || api.KeyFile != "/etc/agent/api.key" ||
		api.ClientCAFile != "/etc/agent/panel-ca.crt" {
		t.Fatalf("tls files = %+v", api)
	}
}

func TestAgentAPIMTLSRequiresEveryTLSFile(t *testing.T) {
	cases := map[string]string{
		"cert missing": `
    transport: mtls
    listen: "0.0.0.0:7443"
    advertise: node.example.com:7443
    key_file: /etc/agent/api.key
    client_ca_file: /etc/agent/panel-ca.crt`,
		"key missing": `
    transport: mtls
    listen: "0.0.0.0:7443"
    advertise: node.example.com:7443
    cert_file: /etc/agent/api.crt
    client_ca_file: /etc/agent/panel-ca.crt`,
		"ca missing": `
    transport: mtls
    listen: "0.0.0.0:7443"
    advertise: node.example.com:7443
    cert_file: /etc/agent/api.crt
    key_file: /etc/agent/api.key`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, "agent:\n  api:"+body+"\n")); err == nil {
				t.Fatal("an incomplete mTLS block must fail the load")
			}
		})
	}
}

func TestAgentAPILoopbackRejectsTLSMaterial(t *testing.T) {
	if _, err := Load(writeTemp(t, `
agent:
  api:
    cert_file: /etc/agent/api.crt
`)); err == nil {
		t.Fatal("loopback with TLS files must fail instead of silently ignoring them")
	}
}

func TestAgentAPIRejectsUnknownTransport(t *testing.T) {
	for _, transport := range []string{"tls", "http", "Tunnel"} {
		t.Run(transport, func(t *testing.T) {
			if _, err := Load(writeTemp(t, "agent:\n  api:\n    transport: "+transport+"\n")); err == nil {
				t.Fatalf("transport %q must fail", transport)
			}
		})
	}
}

// TestAgentConfigExampleParses pins the shipped agent example to the loader, so
// a new key cannot be documented without being accepted.
func TestAgentConfigExampleParses(t *testing.T) {
	cfg, err := Load("../../deploy/agent.config.example.yaml")
	if err != nil {
		t.Fatalf("deploy/agent.config.example.yaml does not parse: %v", err)
	}
	if got := cfg.Agent.API.ResolvedTransport(); got != AgentAPITransportLoopback {
		t.Fatalf("example transport = %q, want loopback", got)
	}
}

// P8-5 hardening: a wildcard mTLS bind has no dialable address of its own, so
// the loader refuses it unless advertise names the origin the panel should use.
func TestAgentAPIMTLSWildcardListenRequiresAdvertise(t *testing.T) {
	body := `
agent:
  api:
    transport: mtls
    listen: "0.0.0.0:7443"
    cert_file: /etc/agent/api.crt
    key_file: /etc/agent/api.key
    client_ca_file: /etc/agent/panel-ca.crt
`
	_, err := Load(writeTemp(t, body))
	if err == nil {
		t.Fatal("mTLS wildcard listen without advertise must fail the load")
	}
	if !strings.Contains(err.Error(), "advertise") {
		t.Fatalf("error should name the missing advertise key: %v", err)
	}
}

func TestAgentAPIAdvertiseNormalization(t *testing.T) {
	cases := []struct{ advertise, transport, want string }{
		{"node.example.com:7443", AgentAPITransportMTLS, "https://node.example.com:7443"},
		{"https://node.example.com:7443", AgentAPITransportMTLS, "https://node.example.com:7443"},
		{"https://node.example.com", AgentAPITransportMTLS, "https://node.example.com"},
		{"https://[2001:db8::1]:7443", AgentAPITransportMTLS, "https://[2001:db8::1]:7443"},
		{"127.0.0.1:17443", AgentAPITransportLoopback, "http://127.0.0.1:17443"},
		{"http://localhost:17443", AgentAPITransportLoopback, "http://localhost:17443"},
		{"  http://127.0.0.1:7443  ", AgentAPITransportLoopback, "http://127.0.0.1:7443"},
	}
	for _, tc := range cases {
		t.Run(tc.advertise, func(t *testing.T) {
			got, err := NormalizeAgentAPIAdvertise(tc.advertise, tc.transport)
			if err != nil {
				t.Fatalf("normalize %q: %v", tc.advertise, err)
			}
			if got != tc.want {
				t.Fatalf("normalize %q = %q, want %q", tc.advertise, got, tc.want)
			}
		})
	}
}

func TestAgentAPIAdvertiseRejectsBadShapes(t *testing.T) {
	cases := []struct{ advertise, transport string }{
		{"http://node.example.com:7443", AgentAPITransportMTLS},
		{"https://127.0.0.1:7443", AgentAPITransportLoopback},
		{"node.example.com:7443", AgentAPITransportLoopback}, // http on a routable host
		{"node.example.com", AgentAPITransportMTLS},          // bare host has no port
		{"node.example.com:0", AgentAPITransportMTLS},
		{"https://0.0.0.0:7443", AgentAPITransportMTLS},
		{"https://[::]:7443", AgentAPITransportMTLS},
		{"https://node.example.com:7443/", AgentAPITransportMTLS},
		{"https://node.example.com:7443/v1", AgentAPITransportMTLS},
		{"https://node.example.com:7443?x=1", AgentAPITransportMTLS},
		{"https://node.example.com:7443#f", AgentAPITransportMTLS},
		{"https://user:pass@node.example.com:7443", AgentAPITransportMTLS},
	}
	for _, tc := range cases {
		t.Run(tc.transport+" "+tc.advertise, func(t *testing.T) {
			if got, err := NormalizeAgentAPIAdvertise(tc.advertise, tc.transport); err == nil {
				t.Fatalf("advertise %q/%s accepted as %q", tc.advertise, tc.transport, got)
			}
		})
	}
}

func TestAgentAPIAdvertiseLoadsAndKeepsBind(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
agent:
  api:
    transport: mtls
    listen: "0.0.0.0:7443"
    advertise: "https://node.example.com:7443"
    cert_file: /etc/agent/api.crt
    key_file: /etc/agent/api.key
    client_ca_file: /etc/agent/panel-ca.crt
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.Agent.API.ResolvedListen(); got != "0.0.0.0:7443" {
		t.Fatalf("listen = %q; advertise must not replace the bind address", got)
	}
	if got := cfg.Agent.API.ResolvedAdvertise(); got != "https://node.example.com:7443" {
		t.Fatalf("advertise = %q", got)
	}
	if got, err := NormalizeAgentAPIAdvertise(cfg.Agent.API.ResolvedAdvertise(),
		cfg.Agent.API.ResolvedTransport()); err != nil || got != "https://node.example.com:7443" {
		t.Fatalf("normalized advertise = %q/%v", got, err)
	}
}

func TestAgentAPILoopbackAdvertiseStaysLoopbackHTTP(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
agent:
  api:
    listen: "127.0.0.1:7443"
    advertise: "http://127.0.0.1:17443"
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.Agent.API.ResolvedAdvertise(); got != "http://127.0.0.1:17443" {
		t.Fatalf("advertise = %q", got)
	}
}
