package nodehub

// P8-7 routing-decision tests: a successful tunnel connection marks
// api_transport=tunnel and persists it, an explicit mtls choice is not
// downgraded, and a node that never tunneled (including the home node) stays
// eligible for the loopback fallback.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTunnelTransportTest(t *testing.T, nodeID string) (*TunnelHub, *Registry, string, *httptest.Server) {
	t.Helper()
	reg, _, path := newTestRegistry(t)
	if _, err := reg.Create(context.Background(), CreateInput{NodeID: nodeID, Name: nodeID}); err != nil {
		t.Fatalf("create %s: %v", nodeID, err)
	}
	hub := NewTunnelHub(TunnelOptions{Logger: testLogger(), Registry: reg})
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleTunnel))
	t.Cleanup(srv.Close)
	return hub, reg, path, srv
}

func TestTunnelFirstConnectMarksAPITransport(t *testing.T) {
	hub, reg, path, srv := newTunnelTransportTest(t, "node-1")
	if hub.TunnelRequired("node-1") {
		t.Fatal("node is tunnel-required before it ever connected")
	}
	if rec, _ := reg.Get("node-1"); rec.APITransport != APITransportLoopback {
		t.Fatalf("initial api_transport = %q, want loopback", rec.APITransport)
	}

	conn := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "node-1 tunnel live")
	waitFor(t, func() bool {
		rec, ok := reg.Get("node-1")
		return ok && rec.APITransport == APITransportTunnel
	}, "api_transport marked tunnel")
	if !hub.TunnelRequired("node-1") {
		t.Fatal("TunnelRequired is false after a successful connection")
	}

	// The mark is durable: a panel restart loads it from the same database.
	reloaded := reloadTestRegistry(t, path)
	if rec, ok := reloaded.Get("node-1"); !ok || rec.APITransport != APITransportTunnel {
		t.Fatalf("reloaded api_transport = %q/%v, want tunnel/true", rec.APITransport, ok)
	}

	// A later disconnect keeps the node tunnel-required for this process.
	conn.Close()
	waitFor(t, func() bool { return !hub.TunnelLive("node-1") }, "node-1 tunnel gone")
	if !hub.TunnelRequired("node-1") {
		t.Fatal("TunnelRequired went false after the tunnel disconnected")
	}
}

func TestTunnelConnectDoesNotDowngradeMTLS(t *testing.T) {
	hub, reg, _, srv := newTunnelTransportTest(t, "node-1")
	ctx := context.Background()
	if err := reg.SetAPITransport(ctx, "node-1", APITransportMTLS); err != nil {
		t.Fatalf("set mtls: %v", err)
	}
	if !hub.TunnelRequired("node-1") {
		t.Fatal("explicit mtls node is not tunnel-required")
	}

	mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "node-1 tunnel live")
	waitFor(t, func() bool {
		rec, ok := reg.Get("node-1")
		return ok && rec.APITransport == APITransportMTLS
	}, "mtls choice preserved")
}

func TestTunnelRequiredLeavesLoopbackAndHomeNodesAlone(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "home", Name: "home"}); err != nil {
		t.Fatalf("create home: %v", err)
	}
	if err := reg.SetHome(ctx, "home"); err != nil {
		t.Fatalf("set home: %v", err)
	}
	hub := NewTunnelHub(TunnelOptions{Logger: testLogger(), Registry: reg})

	if hub.TunnelRequired("home") {
		t.Fatal("loopback home node became tunnel-required without a tunnel")
	}
	if hub.TunnelRequired("ghost") {
		t.Fatal("unknown node is tunnel-required")
	}
	if hub.TunnelRequired("") {
		t.Fatal("empty node id is tunnel-required")
	}
}

func TestSetAPITransportPersistsAndValidates(t *testing.T) {
	reg, db, path := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := reg.SetAPITransport(ctx, "node-1", APITransportTunnel); err != nil {
		t.Fatalf("set tunnel: %v", err)
	}
	rec, _ := reg.Get("node-1")
	if rec.APITransport != APITransportTunnel {
		t.Fatalf("cache api_transport = %q", rec.APITransport)
	}
	var stored string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT api_transport FROM nodes WHERE node_id = 'node-1'`).Scan(&stored); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if stored != APITransportTunnel {
		t.Fatalf("persisted api_transport = %q", stored)
	}
	reloaded := reloadTestRegistry(t, path)
	if rec, _ := reloaded.Get("node-1"); rec.APITransport != APITransportTunnel {
		t.Fatalf("reloaded api_transport = %q, want tunnel", rec.APITransport)
	}

	if err := reg.SetAPITransport(ctx, "node-1", "carrier-pigeon"); !errors.Is(err, ErrInvalidAPITransport) {
		t.Fatalf("invalid transport err = %v, want ErrInvalidAPITransport", err)
	}
	if rec, _ := reg.Get("node-1"); rec.APITransport != APITransportTunnel {
		t.Fatalf("invalid set changed the row to %q", rec.APITransport)
	}
	if err := reg.SetAPITransport(ctx, "ghost", APITransportTunnel); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown node err = %v, want ErrNodeNotFound", err)
	}
}
