package agentcore

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateCertRequest(t *testing.T) {
	req, err := validateCertRequest(SiteCertRequest{
		SiteID: " Blog ", Domains: []string{"Example.COM.", "www.example.com", "example.com"},
		Email: "acme-test@saopanel.local", Directory: "https://127.0.0.1:14000/dir",
	})
	if err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	if req.SiteID != "blog" || len(req.Domains) != 2 || req.Domains[0] != "example.com" {
		t.Fatalf("normalized request = %+v", req)
	}
	if req.Profile != "" {
		t.Fatalf("DNS certificate profile = %q, want CA default", req.Profile)
	}

	ipReq, err := validateCertRequest(SiteCertRequest{
		SiteID: "ip", Domains: []string{"23.94.128.9"}, Email: "a@b",
	})
	if err != nil {
		t.Fatalf("IP certificate refused: %v", err)
	}
	if len(ipReq.Domains) != 1 || ipReq.Domains[0] != "23.94.128.9" || ipReq.Profile != "shortlived" {
		t.Fatalf("IP request = %+v, want shortlived profile", ipReq)
	}
	mixed, err := validateCertRequest(SiteCertRequest{
		SiteID: "mix", Domains: []string{"Example.COM.", "2001:DB8::1"}, Email: "a@b",
	})
	if err != nil || mixed.Profile != "shortlived" ||
		len(mixed.Domains) != 2 || mixed.Domains[0] != "example.com" || mixed.Domains[1] != "2001:db8::1" {
		t.Fatalf("mixed request = %+v, %v", mixed, err)
	}

	cases := []struct {
		name string
		req  SiteCertRequest
		code string
	}{
		{"no email", SiteCertRequest{SiteID: "blog", Domains: []string{"example.com"}}, codeACMEEmailRequired},
		{"no domains", SiteCertRequest{SiteID: "blog", Email: "a@b"}, codeCertDomainRequired},
		{"bad ip", SiteCertRequest{SiteID: "blog", Domains: []string{"999.1.1.1"}, Email: "a@b"}, "args_invalid"},
		{"bad directory", SiteCertRequest{SiteID: "blog", Domains: []string{"example.com"}, Email: "a@b", Directory: "ftp://x"}, "args_invalid"},
		{"bad domain", SiteCertRequest{SiteID: "blog", Domains: []string{"not a host"}, Email: "a@b"}, "args_invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := validateCertRequest(c.req)
			if err == nil {
				t.Fatal("accepted")
			}
			if got := errorCode(err); got != c.code {
				t.Fatalf("code = %q, want %q", got, c.code)
			}
		})
	}
}

func TestInstallCertificateWritesModesAndMetadata(t *testing.T) {
	m, fake, dir := newTestSite(t)
	m.opts.CertDir = filepath.Join(dir, "certs")
	certPEM, keyPEM := selfSigned(t, "example.com")
	res := m.installCertificate(context.Background(), SiteCertRequest{
		SiteID: "blog", Domains: []string{"example.com"},
	}, certPEM, keyPEM)
	if !res.OK {
		t.Fatalf("install failed: %+v", res)
	}
	if res.Serial == "" || res.FingerprintSHA256 == "" || res.NotAfter.IsZero() {
		t.Fatalf("metadata = %+v", res)
	}
	certPath := filepath.Join(m.opts.CertDir, "example.com", "fullchain.pem")
	keyPath := filepath.Join(m.opts.CertDir, "example.com", "privkey.pem")
	if fi, err := os.Stat(keyPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v, %v", fi, err)
	}
	if fi, err := os.Stat(certPath); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("cert mode = %v, %v", fi, err)
	}
	if !fake.reloaded() {
		t.Fatal("nginx was not reloaded")
	}
}

func TestInstallCertificateRollsBackAWrongNewCertificate(t *testing.T) {
	m, fake, dir := newTestSite(t)
	m.opts.CertDir = filepath.Join(dir, "certs")
	oldCert, oldKey := selfSigned(t, "example.com")
	target := filepath.Join(m.opts.CertDir, "example.com")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "fullchain.pem"), oldCert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "privkey.pem"), oldKey, 0o600); err != nil {
		t.Fatal(err)
	}
	fake.failTest = -1
	newCert, newKey := selfSigned(t, "example.com")
	res := m.installCertificate(context.Background(), SiteCertRequest{
		SiteID: "blog", Domains: []string{"example.com"},
	}, newCert, newKey)
	if res.OK || res.Code != "nginx_test_failed" {
		t.Fatalf("install = %+v, want nginx_test_failed", res)
	}
	got, err := os.ReadFile(filepath.Join(target, "fullchain.pem"))
	if err != nil || string(got) != string(oldCert) {
		t.Fatalf("old certificate was not restored: %v", err)
	}
	gotKey, err := os.ReadFile(filepath.Join(target, "privkey.pem"))
	if err != nil || string(gotKey) != string(oldKey) {
		t.Fatalf("old key was not restored: %v", err)
	}
}

func TestHTTP01WriterPresentsAndCleansUp(t *testing.T) {
	root := t.TempDir()
	w := &http01Writer{root: root}
	if err := w.Present("example.com", "token", "key-auth"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".well-known", "acme-challenge", "token")
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "key-auth" {
		t.Fatalf("token = %q, %v", raw, err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("token mode = %v, %v", fi, err)
	}
	if err := w.CleanUp("example.com", "token", "key-auth"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("token was not removed: %v", err)
	}
	if err := w.Present("example.com", "../escape", "x"); err == nil {
		t.Fatal("a path token was accepted")
	}
}

func TestCertificateMetadataIsTheLeaf(t *testing.T) {
	certPEM, _ := selfSigned(t, "example.com")
	meta, err := certificateMetadata(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Serial == "" || len(meta.FingerprintSHA256) != 64 {
		t.Fatalf("metadata = %+v", meta)
	}
}

func selfSigned(t *testing.T, domain string) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()),
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     []string{domain},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(90 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if strings.TrimSpace(string(certPEM)) == "" || strings.TrimSpace(string(keyPEM)) == "" {
		t.Fatal("empty test certificate")
	}
	return certPEM, keyPEM
}

func TestIPCertificateCSRHasNoCommonName(t *testing.T) {
	csr, _, err := newIPCertificateCSR([]string{"23.94.128.9", "www.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if csr.Subject.CommonName != "" {
		t.Fatalf("IP CSR common name = %q, want empty", csr.Subject.CommonName)
	}
	if len(csr.IPAddresses) != 1 || csr.IPAddresses[0].String() != "23.94.128.9" {
		t.Fatalf("IP SANs = %v", csr.IPAddresses)
	}
	if len(csr.DNSNames) != 1 || csr.DNSNames[0] != "www.example.com" {
		t.Fatalf("DNS SANs = %v", csr.DNSNames)
	}
	if err := csr.CheckSignature(); err != nil {
		t.Fatalf("CSR signature: %v", err)
	}
}
