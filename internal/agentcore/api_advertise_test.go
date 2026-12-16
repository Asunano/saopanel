package agentcore

// P8-5 hardening: a wildcard mTLS bind cannot report its own socket as a
// dialable origin. The listener binds Listen; Hello reports Advertise.

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/internal/config"
)

func newMTLSAdvertiseServer(t *testing.T, listen, advertise string) *APIServer {
	t.Helper()
	pki := newMTLSTestPKI(t, "agent-advertise-ca", "panel-advertise")
	certFile, keyFile, caFile := pki.files(t)
	s, err := NewAPIServer(&Agent{opts: Options{Version: "0.2.0"}, id: "n_advertise"},
		APIOptions{
			Listen: listen, Advertise: advertise, Transport: config.AgentAPITransportMTLS,
			CertFile: certFile, KeyFile: keyFile, ClientCAFile: caFile,
			TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
		})
	if err != nil {
		t.Fatalf("NewAPIServer mtls advertise %q: %v", advertise, err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("start mtls advertise %q: %v", advertise, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return s
}

func TestAPIMTLSWildcardListenRequiresAdvertise(t *testing.T) {
	pki := newMTLSTestPKI(t, "agent-advertise-ca", "panel-advertise")
	certFile, keyFile, caFile := pki.files(t)
	_, err := NewAPIServer(&Agent{id: "n_wildcard"}, APIOptions{
		Listen: "0.0.0.0:0", Transport: config.AgentAPITransportMTLS,
		CertFile: certFile, KeyFile: keyFile, ClientCAFile: caFile,
		TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
	})
	if err == nil {
		t.Fatal("mTLS wildcard listen without advertise started")
	}
	if !strings.Contains(err.Error(), "advertise") {
		t.Fatalf("error should name advertise: %v", err)
	}
}

func TestAPIMTLSWildcardListenReportsAdvertise(t *testing.T) {
	s := newMTLSAdvertiseServer(t, "0.0.0.0:0", "node.example.com:7443")
	if got := s.BaseURL(); got != "https://node.example.com:7443" {
		t.Fatalf("BaseURL = %q, want the https advertise origin", got)
	}
	host, _, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatalf("Addr = %q: %v", s.Addr(), err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsUnspecified() {
		t.Fatalf("Addr = %q, want a wildcard bind, not the advertised host", s.Addr())
	}
	if strings.Contains(s.Addr(), "node.example.com") {
		t.Fatalf("Addr = %q; advertise changed the actual bind", s.Addr())
	}
	if local := s.LocalURL(); local == s.BaseURL() || !strings.HasPrefix(local, "https://") {
		t.Fatalf("LocalURL = %q, want the bound https origin, not advertise", local)
	}
}

func TestAPIMTLSAdvertiseRejectsBadShapes(t *testing.T) {
	for _, advertise := range []string{
		"http://node.example.com:7443",
		"https://0.0.0.0:7443",
		"https://[::]:7443",
		"https://node.example.com:7443/v1",
		"https://node.example.com:7443?x=1",
		"https://user:pass@node.example.com:7443",
	} {
		t.Run(advertise, func(t *testing.T) {
			pki := newMTLSTestPKI(t, "agent-advertise-ca", "panel-advertise")
			certFile, keyFile, caFile := pki.files(t)
			_, err := NewAPIServer(&Agent{id: "n_bad_advertise"}, APIOptions{
				Listen: "127.0.0.1:0", Advertise: advertise, Transport: config.AgentAPITransportMTLS,
				CertFile: certFile, KeyFile: keyFile, ClientCAFile: caFile,
				TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
			})
			if err == nil {
				t.Fatalf("mTLS advertise %q started", advertise)
			}
		})
	}
}

// A loopback listener keeps plain HTTP even when advertise restates the origin
// with the same scheme and a different port.
func TestAPILoopbackAdvertiseReportsHTTPWithoutMovingBind(t *testing.T) {
	s, err := NewAPIServer(&Agent{opts: Options{Version: "0.2.0"}, id: "n_loop_advertise"},
		APIOptions{
			Listen: "127.0.0.1:0", Advertise: "http://127.0.0.1:17443",
			TokenFile: writeTokenFile(t, mtlsTestToken, 0o600), Logger: discardLogger(),
		})
	if err != nil {
		t.Fatalf("NewAPIServer loopback advertise: %v", err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("start loopback advertise: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	if got := s.BaseURL(); got != "http://127.0.0.1:17443" {
		t.Fatalf("BaseURL = %q, want the http advertise origin", got)
	}
	if strings.Contains(s.Addr(), "17443") {
		t.Fatalf("Addr = %q; advertise must not move the bind", s.Addr())
	}
	if local := s.LocalURL(); local != "http://"+s.Addr() {
		t.Fatalf("LocalURL = %q, want the bound origin http://%s", local, s.Addr())
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+s.Addr()+apiPathHealth, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+mtlsTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("bound listener: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health on the bound listener = %d, want 200", resp.StatusCode)
	}
}
