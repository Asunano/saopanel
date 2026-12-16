package agentcore

// P8-5 hardening: every TLS file is proven readable and usable at startup.
// A missing file, a certificate/key mismatch or a CA pool with no certificate
// stops the agent before a listener exists.

import (
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/config"
)

func newMTLSStartupServer(t *testing.T, certFile, keyFile, caFile string) (*APIServer, error) {
	t.Helper()
	return NewAPIServer(&Agent{id: "n_tls_startup"}, APIOptions{
		Listen: "127.0.0.1:0", Transport: config.AgentAPITransportMTLS,
		CertFile: certFile, KeyFile: keyFile, ClientCAFile: caFile,
		TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
	})
}

func TestAPIMTLSStartupRejectsBadTLSFiles(t *testing.T) {
	pki := newMTLSTestPKI(t, "agent-startup-ca", "panel-startup")
	certFile, keyFile, caFile := pki.files(t)
	other := newMTLSTestPKI(t, "other-startup-ca", "other-panel")
	_, otherKey, _ := other.files(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.pem")
	garbage := filepath.Join(dir, "garbage.pem")
	writeMTLSPEM(t, garbage, []byte("not a certificate or key\n"))
	empty := filepath.Join(dir, "empty.pem")
	writeMTLSPEM(t, empty, nil)

	cases := []struct {
		name, cert, key, ca, want string
	}{
		{"missing cert", missing, keyFile, caFile, "cert_file"},
		{"missing key", certFile, missing, caFile, "key_file"},
		{"missing ca", certFile, keyFile, missing, "client_ca_file"},
		{"mismatched key", certFile, otherKey, caFile, "matching keypair"},
		{"cert not pem", garbage, keyFile, caFile, "keypair"},
		{"key not pem", certFile, garbage, caFile, "keypair"},
		{"ca not pem", certFile, keyFile, garbage, "no usable certificate"},
		{"ca empty", certFile, keyFile, empty, "no usable certificate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newMTLSStartupServer(t, tc.cert, tc.key, tc.ca)
			if err == nil {
				t.Fatalf("%s started", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestAPIMTLSStartupNamesTheMissingFile(t *testing.T) {
	pki := newMTLSTestPKI(t, "agent-startup-ca", "panel-startup")
	_, keyFile, caFile := pki.files(t)
	missing := filepath.Join(t.TempDir(), "absent.crt")
	_, err := newMTLSStartupServer(t, missing, keyFile, caFile)
	if err == nil {
		t.Fatal("missing cert_file started")
	}
	if !strings.Contains(err.Error(), missing) {
		t.Fatalf("error = %v, want the missing path %q", err, missing)
	}
}

func TestAPIMTLSStartupAcceptsMatchingMaterial(t *testing.T) {
	s, _ := newMTLSTestServer(t)
	if s.Addr() == "" {
		t.Fatal("mTLS listener did not start with a matching pair and non-empty CA")
	}
}
