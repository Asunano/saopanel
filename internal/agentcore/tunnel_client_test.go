package agentcore

// Client-level tunnel tests: URL derivation, the handshake contract, and the
// two ways a connection must die (malformed frame, inconsistent stream state).
// The proxy behaviour lives in tunnel_proxy_test.go.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

func TestDeriveTunnelURL(t *testing.T) {
	cases := []struct {
		server string
		want   string
		bad    bool
	}{
		{server: "ws://127.0.0.1:8080/agent", want: "ws://127.0.0.1:8080/agent/tunnel"},
		{server: "wss://panel.example.com/agent", want: "wss://panel.example.com/agent/tunnel"},
		{server: "wss://panel.example.com/agent/", want: "wss://panel.example.com/agent/tunnel"},
		{server: "ws://127.0.0.1:8080", want: "ws://127.0.0.1:8080/agent/tunnel"},
		{server: "http://127.0.0.1:8080/agent", bad: true},
		{server: "wss://panel.example.com/other", bad: true},
		{server: "wss://panel.example.com/agent?token=x", bad: true},
		{server: "wss://user:pass@panel.example.com/agent", bad: true},
		{server: "wss:///agent", bad: true},
	}
	for _, tc := range cases {
		got, err := DeriveTunnelURL(tc.server)
		if tc.bad {
			if err == nil {
				t.Errorf("DeriveTunnelURL(%q) = %q, want error", tc.server, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("DeriveTunnelURL(%q): %v", tc.server, err)
			continue
		}
		if got != tc.want {
			t.Errorf("DeriveTunnelURL(%q) = %q, want %q", tc.server, got, tc.want)
		}
	}
}

func TestNewTunnelClientRejectsNonLoopbackAPI(t *testing.T) {
	base := TunnelOptions{Server: "wss://panel.example.com/agent", Token: testNodeToken,
		APIToken: func() (string, error) { return testLocalAdminToken, nil }}
	for _, addr := range []string{
		"http://10.0.0.5:7443",
		"https://127.0.0.1:7443",
		"http://127.0.0.1:7443/api",
		"http://127.0.0.1:7443?x=1",
	} {
		o := base
		o.APIAddr = addr
		if _, err := NewTunnelClient(o); err == nil {
			t.Errorf("NewTunnelClient accepted API address %q", addr)
		}
	}
}

// TestTunnelAuthFailureRetries proves a rejected handshake never yields a
// tunnel and never stops Run: the panel comes back, the agent keeps dialling.
func TestTunnelAuthFailureRetries(t *testing.T) {
	panel := newFakeTunnelPanel(t, "right-token")
	client, err := NewTunnelClient(TunnelOptions{
		Server:   panel.wsBase() + tunnelAgentSuffix,
		Token:    "wrong-token",
		APIAddr:  "http://127.0.0.1:7443",
		APIToken: func() (string, error) { return testLocalAdminToken, nil },
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("new tunnel client: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run = %v, want nil", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not stop")
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for panel.authFail.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if panel.authFail.Load() == 0 {
		t.Fatal("panel never saw a rejected handshake")
	}
	select {
	case err := <-done:
		t.Fatalf("Run returned after an auth failure: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestTunnelMalformedFrameClosesConnection sends a frame the codec cannot read;
// the client must drop the socket rather than resynchronize mid-frame.
func TestTunnelMalformedFrameClosesConnection(t *testing.T) {
	f := newTunnelFixture(t, okHandler("ok"), nil)
	raw := []byte{99, byte(tunnel.TypeRequest), 0, 1, 0, 0, 0, 0, 'x'}
	f.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := f.conn.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatalf("write malformed frame: %v", err)
	}
	assertPanelClosed(t, f.conn)
}

// TestTunnelInconsistentStreamFrame sends a well-formed BODY for a stream that
// never opened; StreamTracker must reject it and close the connection.
func TestTunnelInconsistentStreamFrame(t *testing.T) {
	f := newTunnelFixture(t, okHandler("ok"), nil)
	body, err := tunnel.BodyFrame("ghost", tunnel.PhaseRequest, []byte("x"))
	if err != nil {
		t.Fatalf("build BODY: %v", err)
	}
	f.send(body)
	assertPanelClosed(t, f.conn)
}

// TestTunnelRejectsNonAPIPath keeps the proxy inside /v1/: an ERROR answers the
// rejected stream and the connection keeps serving the next request.
func TestTunnelRejectsNonAPIPath(t *testing.T) {
	f := newTunnelFixture(t, okHandler("ok"), nil)
	f.openRequest("bad", http.MethodGet, "/health", "", nil)
	if meta := f.expectError("bad", 5*time.Second); meta.Code != "invalid_path" {
		t.Fatalf("ERROR code = %q, want invalid_path", meta.Code)
	}
	f.openRequest("good", http.MethodGet, "/v1/health", "", nil)
	if _, body := f.expectFullResponse("good"); string(body) != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
}

// TestTunnelAPITokenFromFile reads the local-admin token from the agent API
// token file, not from a caller-injected provider.
func TestTunnelAPITokenFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(path, []byte("  file-admin-token\n"), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	seen := make(chan string, 1)
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte("ok"))
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) {
		o.APIToken = nil
		o.APITokenFile = path
	})
	f.openRequest("file-token", http.MethodGet, "/v1/health", "", nil)
	f.expectFullResponse("file-token")
	select {
	case got := <-seen:
		if got != "Bearer file-admin-token" {
			t.Fatalf("Authorization = %q, want the file token", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("target never saw the request")
	}
}

func okHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	})
}

// assertPanelClosed waits for the client to close the accepted connection.
func assertPanelClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("connection stayed open after a protocol violation")
	}
}
