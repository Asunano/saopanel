package paneltls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"saopanel/internal/api"
)

func TestPanelTLSHTTPAndHTTPSHealth(t *testing.T) {
	handler := api.New(api.Options{Version: "test", Commit: "deadbeef"})
	httpAddr, stopHTTP := startHTTP(t, handler)
	defer stopHTTP()

	tlsAddr := freeAddr(t)
	svc := New(Options{
		Enabled:    true,
		Listen:     tlsAddr,
		SelfSigned: true,
		CertDir:    t.TempDir(),
	})
	if err := svc.Start(context.Background(), handler); err != nil {
		t.Fatalf("start TLS: %v", err)
	}
	go func() { _ = svc.Serve() }()
	t.Cleanup(func() { shutdownTLS(t, svc) })

	status := svc.Status()
	if !status.Running || status.CertSource != SourceSelfSigned || !status.SelfSigned {
		t.Fatalf("status = %+v", status)
	}
	if strings.Contains(status.CertFile, KeyFileName) {
		t.Fatalf("status exposed the private key path: %q", status.CertFile)
	}

	if code := getHealth(t, "http://"+httpAddr, false); code != http.StatusOK {
		t.Fatalf("HTTP health = %d, want 200", code)
	}
	if code := getHealth(t, "https://"+tlsAddr, true); code != http.StatusOK {
		t.Fatalf("HTTPS health = %d, want 200", code)
	}

	raw, err := tls.Dial("tcp", tlsAddr, &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{"h2"},
	})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	defer raw.Close()
	if got := raw.ConnectionState().NegotiatedProtocol; got != "h2" {
		t.Fatalf("negotiated protocol = %q, want h2", got)
	}
}

func TestSelfSignedCertificateSANValidityAndPermissions(t *testing.T) {
	dir := t.TempDir()
	addr := freeAddr(t)
	svc := New(Options{Enabled: true, Listen: addr, SelfSigned: true, CertDir: dir})
	if err := svc.Start(context.Background(), http.NotFoundHandler()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdownTLS(t, svc)

	certPEM, err := os.ReadFile(filepath.Join(dir, CertFileName))
	if err != nil {
		t.Fatalf("read certificate: %v", err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("certificate is not PEM")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	if leaf.NotAfter.Sub(leaf.NotBefore) < 365*24*time.Hour {
		t.Fatalf("certificate validity = %s, want at least one year", leaf.NotAfter.Sub(leaf.NotBefore))
	}
	if !containsString(leaf.DNSNames, "localhost") {
		t.Fatalf("DNS SANs = %v, want localhost", leaf.DNSNames)
	}
	if !containsIP(leaf.IPAddresses, "127.0.0.1") {
		t.Fatalf("IP SANs = %v, want 127.0.0.1", leaf.IPAddresses)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, KeyFileName))
		if err != nil {
			t.Fatalf("stat key: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("key mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestSelfSignedFilesAreReusedNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	svc := New(Options{Enabled: true, Listen: freeAddr(t), SelfSigned: true, CertDir: dir})
	if err := svc.Start(context.Background(), http.NotFoundHandler()); err != nil {
		t.Fatalf("first start: %v", err)
	}
	firstCert, _ := os.ReadFile(filepath.Join(dir, CertFileName))
	firstKey, _ := os.ReadFile(filepath.Join(dir, KeyFileName))
	shutdownTLS(t, svc)

	second := New(Options{Enabled: true, Listen: freeAddr(t), SelfSigned: true, CertDir: dir})
	if err := second.Start(context.Background(), http.NotFoundHandler()); err != nil {
		t.Fatalf("second start: %v", err)
	}
	defer shutdownTLS(t, second)
	secondCert, _ := os.ReadFile(filepath.Join(dir, CertFileName))
	secondKey, _ := os.ReadFile(filepath.Join(dir, KeyFileName))
	if string(firstCert) != string(secondCert) || string(firstKey) != string(secondKey) {
		t.Fatal("existing generated certificate was overwritten")
	}
}

func TestBadPrivateKeyPermissionsRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not preserve Unix permission bits")
	}
	dir := t.TempDir()
	certPEM, keyPEM, err := makeSelfSigned(Options{Listen: "127.0.0.1:8443"})
	if err != nil {
		t.Fatalf("make pair: %v", err)
	}
	certPath := filepath.Join(dir, "external.crt")
	keyPath := filepath.Join(dir, "external.key")
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o644); err != nil {
		t.Fatalf("write key: %v", err)
	}
	// The test's premise is a world-readable key. WriteFile masks the mode with
	// the process umask, and a hardened host runs with 0077, so chmod explicitly.
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("chmod key: %v", err)
	}

	svc := New(Options{
		Enabled:    true,
		Listen:     freeAddr(t),
		CertFile:   certPath,
		KeyFile:    keyPath,
		SelfSigned: false,
	})
	err = svc.Start(context.Background(), http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), "other users") {
		t.Fatalf("start error = %v, want permission rejection", err)
	}
	if status := svc.Status(); status.Running || status.Error == "" {
		t.Fatalf("status = %+v, want failed", status)
	}
}

func TestBadCertificateLeavesHTTPRescueUsable(t *testing.T) {
	handler := api.New(api.Options{Version: "test"})
	httpAddr, stopHTTP := startHTTP(t, handler)
	defer stopHTTP()

	svc := New(Options{
		Enabled:    true,
		Listen:     freeAddr(t),
		CertFile:   filepath.Join(t.TempDir(), "missing.crt"),
		KeyFile:    filepath.Join(t.TempDir(), "missing.key"),
		SelfSigned: false,
	})
	if err := svc.Start(context.Background(), handler); err == nil {
		t.Fatal("missing certificate must fail")
	}
	if status := svc.Status(); status.Running || status.Error == "" {
		t.Fatalf("status = %+v, want failed and explained", status)
	}
	if code := getHealth(t, "http://"+httpAddr, false); code != http.StatusOK {
		t.Fatalf("HTTP rescue health = %d, want 200", code)
	}
}

func TestOccupiedListenAddressIsReported(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("hold port: %v", err)
	}
	defer ln.Close()

	svc := New(Options{
		Enabled:    true,
		Listen:     ln.Addr().String(),
		SelfSigned: true,
		CertDir:    t.TempDir(),
	})
	err = svc.Start(context.Background(), http.NotFoundHandler())
	if err == nil {
		t.Fatal("occupied address must fail")
	}
	if status := svc.Status(); status.Running || !strings.Contains(status.Error, "listen") {
		t.Fatalf("status = %+v, want listen error", status)
	}
}

func TestExternalCertificateSource(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM, err := makeSelfSigned(Options{Listen: "127.0.0.1:8443"})
	if err != nil {
		t.Fatalf("make pair: %v", err)
	}
	certPath := filepath.Join(dir, "panel.crt")
	keyPath := filepath.Join(dir, "panel.key")
	writePair(t, certPath, certPEM, keyPath, keyPEM)

	svc := New(Options{
		Enabled:    true,
		Listen:     freeAddr(t),
		CertFile:   certPath,
		KeyFile:    keyPath,
		SelfSigned: false,
	})
	if err := svc.Start(context.Background(), http.NotFoundHandler()); err != nil {
		t.Fatalf("start external pair: %v", err)
	}
	defer shutdownTLS(t, svc)
	status := svc.Status()
	if status.CertSource != SourceExternal || status.SelfSigned || status.CertFile != certPath {
		t.Fatalf("status = %+v", status)
	}
}

func TestDisabledListenerDoesNotCreateCertificate(t *testing.T) {
	dir := t.TempDir()
	svc := New(Options{Enabled: false, Listen: ":8443", SelfSigned: true, CertDir: dir})
	if err := svc.Start(context.Background(), http.NotFoundHandler()); err != nil {
		t.Fatalf("disabled start: %v", err)
	}
	status := svc.Status()
	if status.Enabled || status.Running || status.Listen != "" {
		t.Fatalf("status = %+v, want disabled", status)
	}
	if _, err := os.Stat(filepath.Join(dir, CertFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled listener touched certificate storage: %v", err)
	}
}

func TestSelfSignedFalseWithoutPairFails(t *testing.T) {
	svc := New(Options{
		Enabled:    true,
		Listen:     freeAddr(t),
		SelfSigned: false,
		CertDir:    t.TempDir(),
	})
	err := svc.Start(context.Background(), http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), "self_signed") {
		t.Fatalf("start error = %v, want self_signed refusal", err)
	}
	if status := svc.Status(); status.Running || status.Error == "" {
		t.Fatalf("status = %+v, want failed", status)
	}
}

func TestShutdownClosesTLSListener(t *testing.T) {
	addr := freeAddr(t)
	svc := New(Options{Enabled: true, Listen: addr, SelfSigned: true, CertDir: t.TempDir()})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if err := svc.Start(context.Background(), handler); err != nil {
		t.Fatalf("start: %v", err)
	}
	go func() { _ = svc.Serve() }()
	if code := getHealth(t, "https://"+addr, true); code != http.StatusOK {
		t.Fatalf("HTTPS health before shutdown = %d, want 200", code)
	}
	shutdownTLS(t, svc)
	if status := svc.Status(); status.Running {
		t.Fatalf("status still running after shutdown: %+v", status)
	}
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		Timeout:   2 * time.Second,
	}
	if _, err := client.Get("https://" + addr + "/api/health"); err == nil {
		t.Fatal("request after shutdown unexpectedly succeeded")
	}
}

func startHTTP(t *testing.T, h http.Handler) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen HTTP: %v", err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func getHealth(t *testing.T, base string, insecure bool) int {
	t.Helper()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = true
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get(base + "/api/health")
	if err != nil {
		t.Fatalf("GET %s: %v", base, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func shutdownTLS(t *testing.T, svc *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown TLS: %v", err)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free address: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func containsIP(values []net.IP, want string) bool {
	wantIP := net.ParseIP(want)
	for _, value := range values {
		if value.Equal(wantIP) {
			return true
		}
	}
	return false
}

func writePair(t *testing.T, certPath string, certPEM []byte, keyPath string, keyPEM []byte) {
	t.Helper()
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		t.Fatalf("chmod key: %v", err)
	}
}
