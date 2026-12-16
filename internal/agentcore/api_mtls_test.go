package agentcore

// P8-5 agent side: a generated CA issues a server and a panel client
// certificate. The listener is real TLS on 127.0.0.1:0; the tests drive it with
// an http.Client and pin every refusal that matters: no client certificate,
// a client certificate from another CA, plaintext, and a missing bearer token
// even after a valid handshake.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/config"
)

const mtlsTestToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type mtlsTestPKI struct {
	caPEM                       []byte
	serverCert, serverKeyPEM    []byte
	clientCertPEM, clientKeyPEM []byte
	clientCert                  tls.Certificate
	rootPool                    *x509.CertPool
}

func newMTLSTestCA(t *testing.T, name string) (*x509.Certificate, ed25519.PrivateKey, []byte) {
	t.Helper()
	now := time.Now()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// issueMTLSTestCert returns the parsed pair and both PEM files for the caller's
// temporary directory.
func issueMTLSTestCert(t *testing.T, ca *x509.Certificate, caKey ed25519.PrivateKey,
	serial int64, cn string, dns []string, ips []net.IP, eku x509.ExtKeyUsage) (tls.Certificate, []byte, []byte) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{eku},
		DNSNames: dns, IPAddresses: ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, pub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pair, certPEM, keyPEM
}

func newMTLSTestPKI(t *testing.T, caName, clientCN string) *mtlsTestPKI {
	t.Helper()
	caCert, caKey, caPEM := newMTLSTestCA(t, caName)
	_, serverCert, serverKey := issueMTLSTestCert(t, caCert, caKey, 2, "agent.test",
		[]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	clientCert, clientCertPEM, clientKeyPEM := issueMTLSTestCert(t, caCert, caKey, 3, clientCN,
		nil, nil, x509.ExtKeyUsageClientAuth)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("CA PEM did not parse")
	}
	return &mtlsTestPKI{
		caPEM: caPEM, serverCert: serverCert, serverKeyPEM: serverKey,
		clientCertPEM: clientCertPEM, clientKeyPEM: clientKeyPEM,
		clientCert: clientCert, rootPool: pool,
	}
}

func writeMTLSPEM(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func (p *mtlsTestPKI) files(t *testing.T) (certFile, keyFile, caFile string) {
	t.Helper()
	dir := t.TempDir()
	certFile = filepath.Join(dir, "server.crt")
	keyFile = filepath.Join(dir, "server.key")
	caFile = filepath.Join(dir, "client-ca.crt")
	writeMTLSPEM(t, certFile, p.serverCert)
	writeMTLSPEM(t, keyFile, p.serverKeyPEM)
	writeMTLSPEM(t, caFile, p.caPEM)
	return certFile, keyFile, caFile
}

func newMTLSTestServer(t *testing.T) (*APIServer, *mtlsTestPKI) {
	t.Helper()
	pki := newMTLSTestPKI(t, "agent-test-ca", "panel-test")
	certFile, keyFile, caFile := pki.files(t)
	return newMTLSTestServerAt(t, certFile, keyFile, caFile), pki
}

// newMTLSTestServerAt is the rotation-aware variant: the caller owns the three
// paths and can replace them while the listener is up.
func newMTLSTestServerAt(t *testing.T, certFile, keyFile, caFile string) *APIServer {
	t.Helper()
	s, err := NewAPIServer(&Agent{opts: Options{Version: "0.2.0"}, id: "n_mtls"},
		APIOptions{
			Listen: "127.0.0.1:0", Transport: "mtls",
			CertFile: certFile, KeyFile: keyFile, ClientCAFile: caFile,
			TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
		})
	if err != nil {
		t.Fatalf("NewAPIServer mtls: %v", err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("start mtls: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return s
}

func (p *mtlsTestPKI) client(cert *tls.Certificate) *http.Client {
	cfg := &tls.Config{RootCAs: p.rootPool, MinVersion: tls.VersionTLS12}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}

func mtlsHealth(t *testing.T, c *http.Client, base, token string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+apiPathHealth, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return c.Do(req)
}

func TestAPIMTLSAcceptsTrustedClientAndStillRequiresToken(t *testing.T) {
	s, pki := newMTLSTestServer(t)
	base := s.BaseURL()
	if !strings.HasPrefix(base, "https://") {
		t.Fatalf("BaseURL = %q, want https", base)
	}
	resp, err := mtlsHealth(t, pki.client(&pki.clientCert), base, mtlsTestToken)
	if err != nil {
		t.Fatalf("trusted client: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	// The certificate is transport identity only: application auth remains the
	// node's bearer token.
	resp2, err := mtlsHealth(t, pki.client(&pki.clientCert), base, "")
	if err != nil {
		t.Fatalf("trusted client without token: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without token = %d, want 401", resp2.StatusCode)
	}
}

func TestAPIMTLSRejectsNoClientCert(t *testing.T) {
	s, pki := newMTLSTestServer(t)
	if resp, err := mtlsHealth(t, pki.client(nil), s.BaseURL(), mtlsTestToken); err == nil {
		resp.Body.Close()
		t.Fatal("a client without a certificate completed the handshake")
	}
}

func TestAPIMTLSRejectsWrongClientCA(t *testing.T) {
	s, pki := newMTLSTestServer(t)
	other := newMTLSTestPKI(t, "other-ca", "other-panel")
	if resp, err := mtlsHealth(t, pki.client(&other.clientCert), s.BaseURL(), mtlsTestToken); err == nil {
		resp.Body.Close()
		t.Fatal("a client certificate from another CA was accepted")
	}
}

func TestAPIMTLSRejectsPlaintext(t *testing.T) {
	s, _ := newMTLSTestServer(t)
	resp, err := http.Get("http://" + s.Addr() + apiPathHealth)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("plaintext HTTP received 200 from the mTLS listener")
		}
	}
}

func TestAPIMTLSTransportRefusesIncompleteMaterial(t *testing.T) {
	pki := newMTLSTestPKI(t, "agent-test-ca", "panel-test")
	certFile, keyFile, _ := pki.files(t)
	cases := map[string]APIOptions{
		"no cert":      {Transport: "mtls", KeyFile: keyFile, ClientCAFile: certFile},
		"no key":       {Transport: "mtls", CertFile: certFile, ClientCAFile: certFile},
		"no ca":        {Transport: "mtls", CertFile: certFile, KeyFile: keyFile},
		"bad ca":       {Transport: "mtls", CertFile: certFile, KeyFile: keyFile, ClientCAFile: keyFile},
		"bad cert":     {Transport: "mtls", CertFile: keyFile, KeyFile: keyFile, ClientCAFile: certFile},
		"unknown":      {Transport: "tls"},
		"loopback+tls": {Transport: "loopback", CertFile: certFile, KeyFile: keyFile, ClientCAFile: certFile},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			o.Listen = "127.0.0.1:0"
			o.TokenFile = writeTokenFile(t, mtlsTestToken, 0o600)
			o.Logger = discardLogger()
			if _, err := NewAPIServer(&Agent{id: "n_bad"}, o); err == nil {
				t.Fatalf("%s started with an invalid mTLS configuration", name)
			}
		})
	}
}

func TestCheckAPIListenAllowsRoutableOnlyForMTLS(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:7443", ":7443", "192.168.1.5:7443", "[::]:7443"} {
		if err := checkAPIListen(addr, config.AgentAPITransportMTLS); err != nil {
			t.Fatalf("mtls listen %q: %v", addr, err)
		}
		if err := checkAPIListen(addr, config.AgentAPITransportLoopback); err == nil {
			t.Fatalf("loopback listen %q was accepted", addr)
		}
	}
	if err := checkAPIListen("127.0.0.1:7443", config.AgentAPITransportMTLS); err != nil {
		t.Fatalf("loopback with mtls: %v", err)
	}
}

func TestCheckAPIAddrAllowsRoutableOnlyForMTLS(t *testing.T) {
	addr := &net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 7443}
	if err := checkAPIAddr(addr, config.AgentAPITransportMTLS); err != nil {
		t.Fatalf("mtls routable address: %v", err)
	}
	if err := checkAPIAddr(addr, config.AgentAPITransportLoopback); err == nil {
		t.Fatal("loopback transport accepted a routable bound address")
	}
}
