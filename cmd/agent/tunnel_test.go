package main

// Tests for the P8-2b wiring. They stop at the client boundary: a real panel
// endpoint is not available here, so the frame/stream behaviour lives in
// internal/agentcore/tunnel_*_test.go and the process-level handshake stays a
// manual E2E item (plan 20 §P8-6). What is checked here is the part this file
// decides: whether the tunnel starts at all, which address/credential/token
// file it is handed, and that the node credential is re-read rather than frozen
// at startup.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/agentcore"
	"saopanel/internal/config"
	"saopanel/internal/paths"
)

const (
	testTunnelAPIAddr = "http://127.0.0.1:7443"
	testTunnelServer  = "wss://panel.example.com/agent"
	testStartupToken  = "startup-node-token"
	testRotatedToken  = "nct_rotated"
)

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func boolPtr(v bool) *bool { return &v }

func writeTokenFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestAgentTunnelOptionsDisabled: the tunnel is data plane for the loopback API
// and must not exist when that API is off.
func TestAgentTunnelOptionsDisabled(t *testing.T) {
	cfg := config.AgentAPI{Enabled: boolPtr(false)}
	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, "", testStartupToken, cfg, discardLogger())
	if ok {
		t.Fatalf("agentTunnelOptions enabled the tunnel with agent.api.enabled=false: %+v", opts)
	}
}

// TestAgentTunnelOptionsDefaultsEnabled: an absent enabled key means the API is
// on, and the token file falls back to the installation layout.
func TestAgentTunnelOptionsDefaultsEnabled(t *testing.T) {
	root := t.TempDir()
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })

	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, "", testStartupToken,
		config.AgentAPI{}, discardLogger())
	if !ok {
		t.Fatal("agentTunnelOptions disabled the tunnel although agent.api is enabled by default")
	}
	want := filepath.Join(root, "etc", "agent", "api.token")
	if opts.APITokenFile != want {
		t.Fatalf("APITokenFile = %q, want %q", opts.APITokenFile, want)
	}
	if opts.APITokenFile != paths.AgentAPIToken() {
		t.Fatalf("APITokenFile = %q, want the layout's %q", opts.APITokenFile, paths.AgentAPIToken())
	}
}

// TestAgentTunnelOptionsWiring pins the values the agent process passes: the
// control link's panel, the bound API base, the API token file, the build
// version, and no stream cap override.
func TestAgentTunnelOptionsWiring(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	writeTokenFile(t, tokenFile, testRotatedToken)
	apiTokenFile := filepath.Join(t.TempDir(), "api.token")

	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, tokenFile, testStartupToken,
		config.AgentAPI{Enabled: boolPtr(true), TokenFile: apiTokenFile}, discardLogger())
	if !ok {
		t.Fatal("agentTunnelOptions did not enable the tunnel")
	}
	if opts.Server != testTunnelServer {
		t.Errorf("Server = %q, want %q", opts.Server, testTunnelServer)
	}
	if opts.APIAddr != testTunnelAPIAddr {
		t.Errorf("APIAddr = %q, want the bound listener %q", opts.APIAddr, testTunnelAPIAddr)
	}
	if opts.APITokenFile != apiTokenFile {
		t.Errorf("APITokenFile = %q, want %q", opts.APITokenFile, apiTokenFile)
	}
	if opts.Version != Version {
		t.Errorf("Version = %q, want %q", opts.Version, Version)
	}
	if opts.MaxStreamBytes != 0 {
		t.Errorf("MaxStreamBytes = %d, want 0 so the client uses its 8 GiB default", opts.MaxStreamBytes)
	}
	if opts.NodeToken == nil {
		t.Fatal("NodeToken provider is nil; the client would use the startup copy")
	}
	if got := opts.NodeToken(); got != testRotatedToken {
		t.Fatalf("NodeToken() = %q, want the persisted credential %q", got, testRotatedToken)
	}

	// The client accepts these options and derives the documented route. This
	// is the constructor check: no dial happens here.
	client, err := agentcore.NewTunnelClient(opts)
	if err != nil {
		t.Fatalf("NewTunnelClient: %v", err)
	}
	if got := client.TunnelURL(); got != "wss://panel.example.com/agent/tunnel" {
		t.Fatalf("TunnelURL = %q, want the /agent/tunnel route", got)
	}
}

// TestAgentTunnelOptionsTokenRotation rewrites the credential file the way the
// enrollment handshake does and asks the provider again: the tunnel must dial
// with the new nct_ without a restart, and fall back only when the file is
// gone or empty.
func TestAgentTunnelOptionsTokenRotation(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	writeTokenFile(t, tokenFile, "nct_first")

	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, tokenFile, testStartupToken,
		config.AgentAPI{Enabled: boolPtr(true), TokenFile: "unused"}, discardLogger())
	if !ok {
		t.Fatal("agentTunnelOptions did not enable the tunnel")
	}
	if got := opts.NodeToken(); got != "nct_first" {
		t.Fatalf("first dial token = %q, want nct_first", got)
	}
	writeTokenFile(t, tokenFile, testRotatedToken)
	if got := opts.NodeToken(); got != testRotatedToken {
		t.Fatalf("token after rotation = %q, want %q", got, testRotatedToken)
	}
	// The client prefers the provider over the startup copy. Before rotation the
	// file and the fallback differed, so the first check above already proved it.
	if got := opts.Token; got != testStartupToken {
		t.Fatalf("fallback Token = %q, want the startup value %q", got, testStartupToken)
	}

	if err := os.Remove(tokenFile); err != nil {
		t.Fatalf("remove token file: %v", err)
	}
	if got := opts.NodeToken(); got != testStartupToken {
		t.Fatalf("token without a file = %q, want the startup fallback %q", got, testStartupToken)
	}
	writeTokenFile(t, tokenFile, "   ")
	if got := opts.NodeToken(); got != testStartupToken {
		t.Fatalf("token from an empty file = %q, want the startup fallback %q", got, testStartupToken)
	}
}

// TestStartAgentTunnelDisabledIsQuiet: with the API off the startup path logs
// one line and starts nothing, not even a client that would dial.
func TestStartAgentTunnelDisabledIsQuiet(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	startAgentTunnel(context.Background(), testTunnelAPIAddr, testTunnelServer, "", testStartupToken,
		config.AgentAPI{Enabled: boolPtr(false)}, logger)
	if !strings.Contains(buf.String(), "agent tunnel disabled") {
		t.Fatalf("log = %q, want the disabled line", buf.String())
	}
}

// TestStartAgentTunnelBadServerKeepsAgentRunning: a tunnel that cannot be
// constructed is logged and swallowed. The function has no error return, so an
// operator sees the degradation in the log while the control link keeps going.
func TestStartAgentTunnelBadServerKeepsAgentRunning(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	startAgentTunnel(context.Background(), testTunnelAPIAddr, "https://panel.example.com/agent", "",
		testStartupToken, config.AgentAPI{Enabled: boolPtr(true), TokenFile: "unused"}, logger)
	if !strings.Contains(buf.String(), "agent tunnel not started") {
		t.Fatalf("log = %q, want the construction failure", buf.String())
	}
}

// TestStartAgentTunnelUnknownAPIAddrRefusesToGuess: without a bound listener
// address the client's default port would be a guess; the wiring refuses it.
func TestStartAgentTunnelUnknownAPIAddrRefusesToGuess(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	startAgentTunnel(context.Background(), "", testTunnelServer, "", testStartupToken,
		config.AgentAPI{Enabled: boolPtr(true), TokenFile: "unused"}, logger)
	if !strings.Contains(buf.String(), "agent API address is unknown") {
		t.Fatalf("log = %q, want the unknown-address warning", buf.String())
	}
}

// TestTunnelClientReloadsCredentialOnReconnect closes the fake panel's socket,
// rewrites the credential file the way enrollment does, and waits for the next
// handshake: the reconnect must carry the new nct_. This is the rotation
// requirement at the layer the wiring owns; no real panel is involved.
func TestTunnelClientReloadsCredentialOnReconnect(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	writeTokenFile(t, tokenFile, testRotatedToken)

	auths := make(chan string, 4)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths <- r.Header.Get("Authorization")
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		// Drop the socket at once: every accept is followed by a reconnect,
		// which is the event whose credential this test inspects.
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	panel := "ws" + strings.TrimPrefix(srv.URL, "http")

	opts, ok := agentTunnelOptions(testTunnelAPIAddr, panel+"/agent", tokenFile, testStartupToken,
		config.AgentAPI{Enabled: boolPtr(true), TokenFile: "unused"}, discardLogger())
	if !ok {
		t.Fatal("agentTunnelOptions did not enable the tunnel")
	}
	client, err := agentcore.NewTunnelClient(opts)
	if err != nil {
		t.Fatalf("NewTunnelClient: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run = %v, want nil after cancel", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("tunnel client did not stop")
		}
	}()

	waitAuth := func(want string) {
		t.Helper()
		select {
		case got := <-auths:
			if got != "Bearer "+want {
				t.Fatalf("dial Authorization = %q, want the %q credential", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no dial with credential %q", want)
		}
	}
	waitAuth(testRotatedToken)

	writeTokenFile(t, tokenFile, "nct_after_enrollment")
	waitAuth("nct_after_enrollment")
}

// P8-5 hardening: an mTLS listener accepts only HTTPS with a trusted client
// certificate, while the tunnel proxy speaks plaintext loopback HTTP. The
// wiring must not start the tunnel for that transport at all.
func TestAgentTunnelOptionsDisabledForMTLS(t *testing.T) {
	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, "", testStartupToken,
		config.AgentAPI{Transport: config.AgentAPITransportMTLS, TokenFile: "unused"}, discardLogger())
	if ok {
		t.Fatalf("agentTunnelOptions enabled the tunnel with transport mtls: %+v", opts)
	}
}

// TestStartAgentTunnelMTLSDoesNotDial proves the wiring returns before a
// client is built: a reachable panel endpoint must see zero handshakes and the
// startup log must say why the path is absent.
func TestStartAgentTunnelMTLSDoesNotDial(t *testing.T) {
	dialed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case dialed <- struct{}{}:
		default:
		}
		http.Error(w, "tunnel disabled for mtls", http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	panel := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent"

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	startAgentTunnel(context.Background(), testTunnelAPIAddr, panel, "", testStartupToken,
		config.AgentAPI{Transport: config.AgentAPITransportMTLS, TokenFile: "unused"}, logger)

	select {
	case <-dialed:
		t.Fatal("an mTLS agent dialled the tunnel endpoint")
	case <-time.After(300 * time.Millisecond):
	}
	if !strings.Contains(buf.String(), "agent.api.transport=mtls") {
		t.Fatalf("log = %q, want the mtls-disabled reason", buf.String())
	}
	if strings.Contains(buf.String(), "agent tunnel started") {
		t.Fatalf("log = %q, want no started line", buf.String())
	}
}

// TestAgentTunnelOptionsLoopbackStillEnabled is the other half of the
// exclusion: loopback transport keeps the tunnel it had before P8-5.
func TestAgentTunnelOptionsLoopbackStillEnabled(t *testing.T) {
	opts, ok := agentTunnelOptions(testTunnelAPIAddr, testTunnelServer, "", testStartupToken,
		config.AgentAPI{Transport: config.AgentAPITransportLoopback, TokenFile: "explicit.token"},
		discardLogger())
	if !ok {
		t.Fatal("agentTunnelOptions disabled the tunnel for transport loopback")
	}
	if opts.APITokenFile != "explicit.token" {
		t.Fatalf("APITokenFile = %q, want explicit.token", opts.APITokenFile)
	}
	if opts.APIAddr != testTunnelAPIAddr {
		t.Fatalf("APIAddr = %q, want %q", opts.APIAddr, testTunnelAPIAddr)
	}
}
