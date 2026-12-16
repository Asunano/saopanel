package agentcore

// P8-5 rotation: the listener must pick up a replaced cert/key/client CA
// without a restart, reject the identities the old CA trusted, and survive a
// bad file without falling back to plaintext.

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mtlsMaterialPaths(dir string) (certFile, keyFile, caFile string) {
	return filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"),
		filepath.Join(dir, "client-ca.crt")
}

// writeMTLSPKI replaces all three files at the same paths, the way an operator
// or a deploy script rotates the set. stamp makes the (mtime, size) signature
// distinguish two equally sized PEM sets, which is exactly what the reloader
// compares.
func writeMTLSPKI(t *testing.T, pki *mtlsTestPKI, certFile, keyFile, caFile string, stamp time.Time) {
	t.Helper()
	writeMTLSPEM(t, certFile, pki.serverCert)
	writeMTLSPEM(t, keyFile, pki.serverKeyPEM)
	writeMTLSPEM(t, caFile, pki.caPEM)
	for _, p := range []string{certFile, keyFile, caFile} {
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

// mtlsClientWith separates the trust root from the presented identity so a test
// can prove both halves of a rotation independently.
func mtlsClientWith(root *x509.CertPool, cert *tls.Certificate) *http.Client {
	cfg := &tls.Config{RootCAs: root, MinVersion: tls.VersionTLS12}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}

func expectMTLSHealth(t *testing.T, c *http.Client, base string, want int) {
	t.Helper()
	resp, err := mtlsHealth(t, c, base, mtlsTestToken)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d", resp.StatusCode, want)
	}
}

func expectMTLSRejected(t *testing.T, c *http.Client, base, what string) {
	t.Helper()
	resp, err := mtlsHealth(t, c, base, mtlsTestToken)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("%s completed the handshake", what)
	}
}

func TestAPIMTLSReloadsServerCertAndClientCA(t *testing.T) {
	oldPKI := newMTLSTestPKI(t, "agent-ca-one", "panel-one")
	newPKI := newMTLSTestPKI(t, "agent-ca-two", "panel-two")
	certFile, keyFile, caFile := mtlsMaterialPaths(t.TempDir())
	writeMTLSPKI(t, oldPKI, certFile, keyFile, caFile, time.Now())
	s := newMTLSTestServerAt(t, certFile, keyFile, caFile)
	base := s.BaseURL()

	expectMTLSHealth(t, oldPKI.client(&oldPKI.clientCert), base, http.StatusOK)

	// Replacing the three files is enough: the next handshake notices the
	// (mtime, size) change and serves the new server certificate to a client
	// that trusts the new CA.
	writeMTLSPKI(t, newPKI, certFile, keyFile, caFile, time.Now().Add(time.Minute))
	expectMTLSHealth(t, newPKI.client(&newPKI.clientCert), base, http.StatusOK)

	// The new client CA is live too: a certificate from the old CA does not
	// authenticate even though the client trusts the new server certificate.
	expectMTLSRejected(t, mtlsClientWith(newPKI.rootPool, &oldPKI.clientCert), base,
		"a client certificate from the replaced CA")
	// And the old trust root no longer verifies the server certificate.
	expectMTLSRejected(t, oldPKI.client(&oldPKI.clientCert), base,
		"a client that only trusts the old CA")

	// SIGHUP's implementation: forcing the re-read swaps back without waiting
	// for a handshake to notice the signature.
	writeMTLSPKI(t, oldPKI, certFile, keyFile, caFile, time.Now().Add(2*time.Minute))
	if err := s.ReloadTLS(); err != nil {
		t.Fatalf("ReloadTLS: %v", err)
	}
	expectMTLSHealth(t, oldPKI.client(&oldPKI.clientCert), base, http.StatusOK)
}

func TestAPIMTLSBadReloadKeepsPreviousIdentityAndRefusesPlaintext(t *testing.T) {
	pki := newMTLSTestPKI(t, "agent-ca-one", "panel-one")
	other := newMTLSTestPKI(t, "agent-ca-other", "panel-other")
	certFile, keyFile, caFile := mtlsMaterialPaths(t.TempDir())
	writeMTLSPKI(t, pki, certFile, keyFile, caFile, time.Now())
	s := newMTLSTestServerAt(t, certFile, keyFile, caFile)
	base := s.BaseURL()
	client := pki.client(&pki.clientCert)
	expectMTLSHealth(t, client, base, http.StatusOK)

	// A key that does not match the certificate is a failed rotation: the
	// previous identity keeps serving and no plaintext listener appears.
	writeMTLSPEM(t, keyFile, other.serverKeyPEM)
	if err := s.ReloadTLS(); err == nil {
		t.Fatal("ReloadTLS accepted a mismatched cert/key pair")
	}
	expectMTLSHealth(t, client, base, http.StatusOK)

	// A CA file with no certificate is also a failed rotation; the previous
	// client CA stays live, so the existing panel client still authenticates.
	writeMTLSPEM(t, keyFile, pki.serverKeyPEM)
	writeMTLSPEM(t, caFile, []byte("not a certificate\n"))
	if err := s.ReloadTLS(); err == nil {
		t.Fatal("ReloadTLS accepted a CA file with no certificate")
	}
	expectMTLSHealth(t, client, base, http.StatusOK)
	if resp, err := http.Get("http://" + s.Addr() + apiPathHealth); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("plaintext received 200 after a failed reload")
		}
	}

	// Fixing the files makes the next forced read succeed.
	writeMTLSPEM(t, caFile, pki.caPEM)
	if err := s.ReloadTLS(); err != nil {
		t.Fatalf("ReloadTLS after repair: %v", err)
	}
	expectMTLSHealth(t, client, base, http.StatusOK)
}
