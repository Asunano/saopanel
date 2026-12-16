package bff

// The P8-7 routing rules at the transport seam: a tunnel call needs no panel
// local token, a tunnel-required node never falls back to a loopback address
// that only exists on that node, and a loopback-only home node still does.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"saopanel/internal/tunnel"
)

// TestTunnelCallNeedsNoLocalToken is the panel-only shape: no
// etc/agent/api.token exists, yet a live tunnel serves the call. The request
// carries no Authorization because the agent injects its own.
func TestTunnelCallNeedsNoLocalToken(t *testing.T) {
	stream := &fakeTunnelStream{respMeta: tunnel.ResponseMeta{Status: http.StatusOK}, body: []byte(`{"ok":true}`)}
	hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: stream}
	c := New(filepath.Join(t.TempDir(), "missing", "api.token"), testLogger())
	c.UseTunnel(hub)

	resp, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if err != nil {
		t.Fatalf("tunnel Do with no local token: %v", err)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %+v", resp)
	}
	for _, h := range hub.meta.Headers {
		if h.Name == "Authorization" {
			t.Fatalf("tunnel request carried Authorization: %+v", h)
		}
	}
}

// TestLoopbackStillRequiresTheLocalToken pins the other half: removing the
// token from the tunnel path must not weaken the loopback transport.
func TestLoopbackStillRequiresTheLocalToken(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "missing", "api.token"), testLogger())
	_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("loopback err = %v, want ErrAgentAPIUnavailable", err)
	}
}

// TestTunnelRequiredNodeNeverFallsBack: a remote node whose tunnel is down must
// answer 503 before the loopback transport ever sees its 127.0.0.1 api_addr.
func TestTunnelRequiredNodeNeverFallsBack(t *testing.T) {
	fallback := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte("panel-local")}}
	hub := &fakeTunnelHub{live: map[string]bool{}, required: map[string]bool{"node-1": true}}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, fallback)

	_, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("Do err = %v, want ErrAgentAPIUnavailable", err)
	}
	if _, err := tt.Stream(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/logs/tail/stream",
	}); !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("Stream err = %v, want ErrAgentAPIUnavailable", err)
	}
	if fallback.calls != 0 || fallback.nodeID != "" {
		t.Fatalf("tunnel-required node reached the loopback fallback: calls=%d node=%q",
			fallback.calls, fallback.nodeID)
	}
}

// TestLoopbackHomeNodeStillFallsBack: a node that is still loopback and has
// never established a tunnel keeps the pre-P8 single-host behaviour.
func TestLoopbackHomeNodeStillFallsBack(t *testing.T) {
	fallback := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte(`{"home":true}`)}}
	hub := &fakeTunnelHub{live: map[string]bool{}, required: map[string]bool{}}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, fallback)

	resp, err := tt.Do(context.Background(), "home", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "home", Path: "/v1/inventory",
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if fallback.calls != 1 || fallback.nodeID != "home" || resp.Status != http.StatusOK {
		t.Fatalf("fallback calls=%d node=%q response=%+v", fallback.calls, fallback.nodeID, resp)
	}
}
