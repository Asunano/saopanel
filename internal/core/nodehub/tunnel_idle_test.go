package nodehub

// The per-stream idle override on the panel side. A REQUEST that names a longer
// idle window keeps a silent agent alive past the hub default; a REQUEST
// without one still ends at the default with idle_timeout.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/tunnel"
)

func newIdleTunnelTest(t *testing.T, idle time.Duration) (*TunnelHub, *Registry, *httptest.Server) {
	t.Helper()
	reg, _, _ := newTestRegistry(t)
	if _, err := reg.Create(context.Background(), CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatalf("create node: %v", err)
	}
	hub := NewTunnelHub(TunnelOptions{
		Logger: testLogger(), Registry: reg, PingEvery: 200 * time.Millisecond, IdleTimeout: idle,
	})
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleTunnel))
	t.Cleanup(srv.Close)
	return hub, reg, srv
}

func TestTunnelStreamIdleOverride(t *testing.T) {
	const hubIdle = 100 * time.Millisecond
	hub, reg, srv := newIdleTunnelTest(t, hubIdle)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "node-1 tunnel live")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// An override of 2s: the agent answers after four times the hub default.
	st, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{
		Method: "GET", Path: "/v1/inventory", IdleTimeoutMS: 2000,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st.StartBody(nil)
	req := readTunnelFrame(t, agent)
	if req.Type != tunnel.TypeRequest {
		t.Fatalf("frame = %+v, want REQUEST", req)
	}
	if end := readTunnelFrame(t, agent); end.Type != tunnel.TypeEnd {
		t.Fatalf("frame = %+v, want request END", end)
	}
	time.Sleep(4 * hubIdle)
	writeTunnelFrame(t, agent, tunnelResponse(t, req.StreamID, tunnel.ResponseMeta{Status: 200}))
	writeTunnelFrame(t, agent, tunnelEnd(t, req.StreamID, tunnel.PhaseResponse))
	if resp, err := st.AwaitResponse(); err != nil || resp.Status != 200 {
		t.Fatalf("override stream = %+v, %v; want 200 past the %s hub default", resp, err, hubIdle)
	}
	if _, err := io.ReadAll(st.Body()); err != nil {
		t.Fatalf("override body: %v", err)
	}
	st.Close()

	// No override: the hub default still ends a silent stream.
	st, err = hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{Method: "GET", Path: "/v1/inventory"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st.StartBody(nil)
	// A stream closed before its response END was read may still have a CANCEL
	// in flight; the new REQUEST is the first frame of the next stream.
	for req = readTunnelFrame(t, agent); req.Type != tunnel.TypeRequest; req = readTunnelFrame(t, agent) {
	}
	readTunnelFrame(t, agent) // request END
	frame := readTunnelFrame(t, agent)
	if frame.Type != tunnel.TypeError || frame.StreamID != req.StreamID {
		t.Fatalf("frame = %+v, want ERROR for %s", frame, req.StreamID)
	}
	meta, err := frame.ParseError()
	if err != nil || meta.Code != tunnelCodeIdleTimeout {
		t.Fatalf("ERROR = %+v, %v; want idle_timeout", meta, err)
	}
	if _, err := st.AwaitResponse(); !errors.Is(err, errTunnelIdleTimeout) {
		t.Fatalf("await = %v, want the idle timeout", err)
	}
	st.Close()
}
