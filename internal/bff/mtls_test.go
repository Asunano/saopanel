package bff

// P8-5 panel side: a real TLS server requires a client certificate, and the BFF
// reaches it only for a node whose api_transport is mtls. The tests pin the
// identity (client cert), the application credential (bearer + approval), the
// https-only address rule and the fail-closed paths: a wrong certificate or a
// missing panel key never falls back to loopback or a tunnel.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/pkg/approvaltoken"
)

type mtlsTestMaterial struct {
	serverCert    tls.Certificate
	clientCertPEM []byte
	clientKeyPEM  []byte
	caPEM         []byte
	caPool        *x509.CertPool
	// caCert/caKey let a test issue a second client identity from the same CA,
	// which is what rotating the panel certificate looks like.
	caCert *x509.Certificate
	caKey  ed25519.PrivateKey
}

func newMTLSTestMaterial(t *testing.T, caName, clientCN string) *mtlsTestMaterial {
	t.Helper()
	now := time.Now()
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: caName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	serverCert, _, _ := issueTestCert(t, caCert, caKey, 2, "agent.test",
		[]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	_, clientCertPEM, clientKeyPEM := issueTestCert(t, caCert, caKey, 3, clientCN,
		nil, nil, x509.ExtKeyUsageClientAuth)

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("CA PEM did not parse")
	}
	return &mtlsTestMaterial{
		serverCert: serverCert, clientCertPEM: clientCertPEM, clientKeyPEM: clientKeyPEM,
		caPEM: caPEM, caPool: pool, caCert: caCert, caKey: caKey,
	}
}

// issueTestCert builds one leaf and returns it as a tls.Certificate. The key is
// PKCS#8 in the returned PEM for tests that write it to disk.
func issueTestCert(t *testing.T, ca *x509.Certificate, caKey ed25519.PrivateKey,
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

func (m *mtlsTestMaterial) clientFiles(t *testing.T) (certFile, keyFile, caFile string) {
	t.Helper()
	dir := t.TempDir()
	certFile = filepath.Join(dir, "panel.crt")
	keyFile = filepath.Join(dir, "panel.key")
	caFile = filepath.Join(dir, "agent-ca.crt")
	for path, data := range map[string][]byte{certFile: m.clientCertPEM, keyFile: m.clientKeyPEM, caFile: m.caPEM} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return certFile, keyFile, caFile
}

func newMTLSServer(t *testing.T, m *mtlsTestMaterial, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{m.serverCert},
		ClientCAs:    m.caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

type mtlsFakeSource map[string]string

func (s mtlsFakeSource) APITransport(nodeID string) string { return s[nodeID] }

type mtlsSeen struct {
	cn, auth, approval, path, body string
}

func captureMTLS(seen *mtlsSeen, handler http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.path = r.URL.Path
		seen.auth = r.Header.Get("Authorization")
		seen.approval = r.Header.Get("X-Approval-Token")
		body, _ := io.ReadAll(r.Body)
		seen.body = string(body)
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			seen.cn = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		handler(w, r)
	})
}

func TestMTLSTransportSendsClientCertTokenAndApproval(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	key := newPanelKey(t)
	m := newMTLSTestMaterial(t, "agent-test-ca", "panel-test")
	var seen mtlsSeen
	srv := newMTLSServer(t, m, captureMTLS(&seen, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"file:new"`)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "2")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	certFile, keyFile, caFile := m.clientFiles(t)

	c := New(writeToken(t, token, 0o600), testLogger())
	c.SetSigner(key)
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{
		CertFile: certFile, KeyFile: keyFile, CAFile: caFile, Logger: testLogger(),
	})
	body := []byte(`{"root":"/srv/s1"}`)
	resp, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodPut, NodeID: "node-1", Path: "/v1/sites/s1", BodyBytes: body,
		Approval: &ApprovalRequest{NodeID: "node-1", Tool: ApprovalToolSitesUpdate, Actor: "alice"},
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` || resp.ETag != `"file:new"` || resp.RetryAfter != "2" {
		t.Fatalf("response = %+v", resp)
	}
	if seen.cn != "panel-test" {
		t.Fatalf("server saw client CN %q, want panel-test", seen.cn)
	}
	if seen.auth != "Bearer "+token {
		t.Fatalf("authorization = %q", seen.auth)
	}
	if seen.path != "/v1/sites/s1" || seen.body != string(body) {
		t.Fatalf("server saw %s %q", seen.path, seen.body)
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), seen.approval, time.Now())
	if err != nil {
		t.Fatalf("approval did not verify: %v", err)
	}
	if claims.NodeID != "node-1" || claims.Tool != ApprovalToolSitesUpdate || claims.Actor != "alice" {
		t.Fatalf("approval claims = %+v", claims)
	}
}

func TestMTLSWrongClientCertFailsClosed(t *testing.T) {
	m := newMTLSTestMaterial(t, "agent-test-ca", "panel-test")
	other := newMTLSTestMaterial(t, "other-ca", "other-panel")
	srv := newMTLSServer(t, m, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	certFile, keyFile, caFile := other.clientFiles(t)

	c := New(writeToken(t, "mtls-token", 0o600), testLogger())
	inner := &fakeTransport{resp: Response{Status: http.StatusOK}}
	c.installTransport(inner)
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{
		CertFile: certFile, KeyFile: keyFile, CAFile: caFile, Logger: testLogger(),
	})
	_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
	if inner.calls != 0 {
		t.Fatalf("a failed mTLS handshake fell back to the inner transport %d time(s)", inner.calls)
	}
}

func TestMTLSNodeWithoutClientCertFailsClosed(t *testing.T) {
	c := New(writeToken(t, "mtls-token", 0o600), testLogger())
	inner := &fakeTransport{resp: Response{Status: http.StatusOK}}
	c.installTransport(inner)
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{Logger: testLogger()})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: method, NodeID: "node-1", Path: "/v1/inventory",
		})
		if !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("%s err = %v, want ErrAgentAPIUnavailable", method, err)
		}
	}
	if inner.calls != 0 {
		t.Fatalf("an mtls node reached the inner transport %d time(s)", inner.calls)
	}
}

// TestMTLSCertificateLoadsOnlyForMTLSNodes: a non-mtls node must keep working
// with paths that do not exist, because the panel is not required to hold an
// mTLS client key when all its nodes are loopback/tunnel.
func TestMTLSCertificateLoadsOnlyForMTLSNodes(t *testing.T) {
	c := New(writeToken(t, "token", 0o600), testLogger())
	inner := &fakeTransport{resp: Response{Status: http.StatusOK}}
	c.installTransport(inner)
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportLoopback}, MTLSOptions{
		CertFile: "/nonexistent/panel.crt", KeyFile: "/nonexistent/panel.key",
		CAFile: "/nonexistent/agent-ca.crt", Logger: testLogger(),
	})
	if _, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	}); err != nil {
		t.Fatalf("non-mtls node: %v", err)
	}
	if inner.calls != 1 {
		t.Fatalf("inner calls = %d, want 1", inner.calls)
	}
}

func TestRouteTransportSelectsByNodeTransport(t *testing.T) {
	inner := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte("inner")}}
	mtls := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte("mtls")}}
	r := newRouteTransport(mtlsFakeSource{"a": APITransportMTLS, "b": APITransportLoopback}, mtls, inner)
	for node, want := range map[string]string{"a": "mtls", "b": "inner", "unknown": "inner"} {
		resp, err := r.Do(context.Background(), node, "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodGet, NodeID: node, Path: "/v1/inventory",
		})
		if err != nil {
			t.Fatalf("node %s: %v", node, err)
		}
		if string(resp.Body) != want {
			t.Fatalf("node %s used %q, want %q", node, resp.Body, want)
		}
	}
}

func TestValidateAddrMTLS(t *testing.T) {
	valid := map[string]string{
		"https://127.0.0.1:7443":     "https://127.0.0.1:7443",
		"https://10.0.0.5:7443":      "https://10.0.0.5:7443",
		"https://node.example:7443":  "https://node.example:7443",
		" https://node.example:7443": "https://node.example:7443",
	}
	for in, want := range valid {
		got, err := validateAddr(in, APITransportMTLS)
		if err != nil || got != want {
			t.Fatalf("validateAddr(%q, mtls) = %q/%v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "http://127.0.0.1:7443", "https://node.example:7443/v1",
		"https://node.example:7443?x=1", "https://user:pass@node.example:7443",
		"node.example:7443", "ftp://node.example:7443",
	} {
		if got, err := validateAddr(in, APITransportMTLS); err == nil {
			t.Fatalf("validateAddr(%q, mtls) accepted as %q", in, got)
		}
	}
	if _, err := validateAddr("https://node.example:7443", APITransportLoopback); err == nil {
		t.Fatal("loopback accepted an https address")
	}
}

// TestMTLSStreamUsesTLS keeps Stream on the same wire as Do: the returned body
// is unread and the client certificate is presented before the status arrives.
func TestMTLSStreamUsesTLS(t *testing.T) {
	m := newMTLSTestMaterial(t, "agent-test-ca", "panel-test")
	var seen mtlsSeen
	srv := newMTLSServer(t, m, captureMTLS(&seen, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "id: 1\ndata: {}\n\n")
	}))
	certFile, keyFile, caFile := m.clientFiles(t)
	c := New(writeToken(t, "token-stream", 0o600), testLogger())
	c.UseMTLS(mtlsFakeSource{"node-1": APITransportMTLS}, MTLSOptions{
		CertFile: certFile, KeyFile: keyFile, CAFile: caFile, Logger: testLogger(),
	})
	resp, err := c.Stream(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/logs/tail/stream",
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("id: 1")) || seen.cn != "panel-test" {
		t.Fatalf("stream = %d %q cn=%q", resp.StatusCode, body, seen.cn)
	}
}
