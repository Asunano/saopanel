package bff

// P8-5 panel rotation: the client keypair is re-read when the file changes and
// when SIGHUP forces it, and a broken replacement fails that call instead of
// reusing a stale certificate.

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestMTLSClientReloadsRotatedCertificate: a replaced panel keypair is offered
// on the next call without restarting the panel, and Client.ReloadMTLS (the
// SIGHUP path) forces the same read. The server pins both certificates to the
// same CA and reports the CN it authenticated.
func TestMTLSClientReloadsRotatedCertificate(t *testing.T) {
	m := newMTLSTestMaterial(t, "agent-test-ca", "panel-one")
	var seen mtlsSeen
	srv := newMTLSServer(t, m, captureMTLS(&seen, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	certFile, keyFile, caFile := m.clientFiles(t)

	c := New(writeToken(t, "token-rotate", 0o600), testLogger())
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{
		CertFile: certFile, KeyFile: keyFile, CAFile: caFile, Logger: testLogger(),
	})
	call := func() {
		t.Helper()
		resp, err := c.Do(context.Background(), srv.URL, ProxyRequest{
			Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
		})
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if resp.Status != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", resp.Status)
		}
	}
	call()
	if seen.cn != "panel-one" {
		t.Fatalf("server saw client CN %q, want panel-one", seen.cn)
	}

	// Replace cert and key; no ReloadMTLS. The next call notices the signature.
	rotateMTLSClientFiles(t, m, certFile, keyFile, 4, "panel-two")
	rotateMTLSClientFiles(t, m, certFile, keyFile, 4, "panel-two")
	call()
	if seen.cn != "panel-two" {
		t.Fatalf("server saw client CN %q after file change, want panel-two", seen.cn)
	}

	// The explicit SIGHUP path re-reads even if the signature says unchanged.
	rotateMTLSClientFiles(t, m, certFile, keyFile, 5, "panel-three")
	if err := c.ReloadMTLS(); err != nil {
		t.Fatalf("ReloadMTLS: %v", err)
	}
	call()
	if seen.cn != "panel-three" {
		t.Fatalf("server saw client CN %q after reload, want panel-three", seen.cn)
	}
}

// TestMTLSClientBadReloadFailsClosed: a broken replacement is a 503 for that
// call, not a silently reused stale certificate and never plaintext. Fixing the
// files lets the following call recover without a restart.

// rotateMTLSClientFiles issues a fresh client identity from the test CA and
// writes it to the paths the transport is watching.
func rotateMTLSClientFiles(t *testing.T, m *mtlsTestMaterial, certFile, keyFile string,
	serial int64, cn string) {
	t.Helper()
	_, certPEM, keyPEM := issueTestCert(t, m.caCert, m.caKey, serial, cn,
		nil, nil, x509.ExtKeyUsageClientAuth)
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	// A distinct mtime keeps the check deterministic even when the new PEM
	// happens to have exactly the old size.
	stamp := time.Now().Add(time.Duration(serial) * time.Minute)
	for _, p := range []string{certFile, keyFile} {
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMTLSClientBadReloadFailsClosed(t *testing.T) {
	m := newMTLSTestMaterial(t, "agent-test-ca", "panel-one")
	srv := newMTLSServer(t, m, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	certFile, keyFile, caFile := m.clientFiles(t)
	c := New(writeToken(t, "token-bad-reload", 0o600), testLogger())
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{
		CertFile: certFile, KeyFile: keyFile, CAFile: caFile, Logger: testLogger(),
	})
	do := func() error {
		_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
			Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
		})
		return err
	}
	if err := do(); err != nil {
		t.Fatalf("initial Do: %v", err)
	}

	// The CA no longer parses, so the next call cannot build a verified client.
	if err := os.WriteFile(caFile, []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := do(); !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err after bad CA = %v, want ErrAgentAPIUnavailable", err)
	}
	if err := c.ReloadMTLS(); err == nil {
		t.Fatal("ReloadMTLS accepted a CA file with no certificate")
	}

	// Restoring the file recovers without a restart: the failed version was
	// never recorded as the cached one.
	if err := os.WriteFile(caFile, m.caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := do(); err != nil {
		t.Fatalf("Do after repair: %v", err)
	}
}
