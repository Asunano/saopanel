package nodehub

// Hub-level tests for the registry projections: the Hello that comes in over a
// real WebSocket, the NodeView it produces and the last_seen write budget.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

func registryHub(t *testing.T, reg *Registry, clk *fakeClock) (*Hub, *httptest.Server) {
	t.Helper()
	h := New(Options{
		Logger: testLogger(), Token: "secret", Registry: reg,
		Heartbeat: 200 * time.Millisecond, OfflineAfter: 30 * time.Second,
		Now: clk.Now,
	})
	srv := httptest.NewServer(http.HandlerFunc(h.HandleWS))
	t.Cleanup(srv.Close)
	return h, srv
}

func TestHubRegistryHelloUpsertHomeAndAPIAddr(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	clk := newClock(time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC))
	h, srv := registryHub(t, reg, clk)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "/agent"),
		http.Header{"Authorization": {"Bearer secret"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hello := testHello("node-1", "web-1")
	hello.APIAddr = "http://127.0.0.1:7443"
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: hello}); err != nil {
		t.Fatal(err)
	}
	readFrame(t, conn) // welcome

	waitFor(t, func() bool { return len(h.List()) == 1 }, "node listed")
	view := h.List()[0]
	if view.Status != "online" || view.Presence != "online" || view.Lifecycle != "active" {
		t.Fatalf("view = %+v", view)
	}
	if view.Home != true {
		t.Fatal("single node was not auto-selected as home")
	}
	if id, ok := h.HomeNodeID(); !ok || id != "node-1" {
		t.Fatalf("home = %q/%v", id, ok)
	}
	if addr, ok := h.AgentAPIAddr("node-1"); !ok || addr != "http://127.0.0.1:7443" {
		t.Fatalf("api addr = %q/%v", addr, ok)
	}
	if !view.HasAgentAPI {
		t.Fatal("has_agent_api = false, want true")
	}
	if view.Name != "web-1" || view.Hostname != "web-1.local" {
		t.Fatalf("identity fields = %+v", view)
	}

	h.DropNode("node-1")
	if _, ok := h.AgentAPIAddr("node-1"); ok {
		t.Fatal("api addr survived DropNode")
	}
	if v, _ := h.View("node-1"); v.Status != "offline" || v.HasAgentAPI {
		t.Fatalf("view after drop = %+v", v)
	}
}

func TestHubRejectsRetiredNodeOnReconnect(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	clk := newClock(time.Now())
	h, srv := registryHub(t, reg, clk)

	conn, _ := dialNode(t, srv, "node-1", "web-1")
	waitFor(t, func() bool { return len(h.List()) == 1 && h.List()[0].Status == "online" }, "node online")
	if err := h.RetireNode(context.Background(), "node-1"); err != nil {
		t.Fatalf("retire: %v", err)
	}
	waitFor(t, func() bool { return h.List()[0].Status == "offline" }, "retired node offline")
	conn.Close()

	// The agent reconnects with the same global token. The upgrade succeeds, the
	// Hello does not: the server closes without a Welcome frame.
	raw, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "/agent"),
		http.Header{"Authorization": {"Bearer secret"}})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := raw.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: testHello("node-1", "web-1")}); err != nil {
		t.Fatal(err)
	}
	raw.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame protocol.Frame
	if err := raw.ReadJSON(&frame); err == nil {
		t.Fatalf("retired node received frame %+v, want close", frame)
	}
	if rec, ok := reg.Get("node-1"); !ok || rec.Status != "retired" {
		t.Fatalf("row = %+v/%v, want retained retired row", rec, ok)
	}
}

func TestHubDoesNotGuessHomeWithTwoNodes(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-2", Name: "web-2"}); err != nil {
		t.Fatal(err)
	}
	clk := newClock(time.Now())
	h, srv := registryHub(t, reg, clk)
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both rows listed")
	if _, ok := h.HomeNodeID(); ok {
		t.Fatal("two nodes must not produce a guessed home")
	}
}

func TestHubLastSeenWriteIsThrottled(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	start := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	clk := newClock(start)
	reg.now = clk.Now // DB timestamps and the hub clock must agree
	h, srv := registryHub(t, reg, clk)
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()
	waitFor(t, func() bool { return len(h.List()) == 1 }, "node listed")

	rec, _ := reg.Get("node-1")
	if rec.LastSeen != start.Format(nodeTimeLayout) {
		t.Fatalf("hello last_seen = %q, want %q", rec.LastSeen, start.Format(nodeTimeLayout))
	}

	// A heartbeat 5s later updates memory but must not write the DB.
	clk.Advance(5 * time.Second)
	h.mu.RLock()
	sess := h.nodes["node-1"].sess
	h.mu.RUnlock()
	h.touch("node-1", sess)
	if rec, _ := reg.Get("node-1"); rec.LastSeen != start.Format(nodeTimeLayout) {
		t.Fatalf("last_seen written inside the 10s window: %q", rec.LastSeen)
	}

	// 11s after the handshake the throttle opens.
	clk.Advance(6 * time.Second)
	h.touch("node-1", sess)
	want := start.Add(11 * time.Second).Format(nodeTimeLayout)
	if rec, _ := reg.Get("node-1"); rec.LastSeen != want {
		t.Fatalf("last_seen = %q, want %q", rec.LastSeen, want)
	}
}

func TestHubListIncludesRetiredRowOffline(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	clk := newClock(time.Now())
	h, _ := registryHub(t, reg, clk)
	if _, err := reg.AttachHello(context.Background(), testHello("node-1", "web-1"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := h.RetireNode(context.Background(), "node-1"); err != nil {
		t.Fatal(err)
	}
	list := h.List()
	if len(list) != 1 {
		t.Fatalf("rows = %d, want 1", len(list))
	}
	if list[0].Status != "offline" || list[0].Lifecycle != "retired" {
		t.Fatalf("view = %+v, want offline/retired", list[0])
	}
	if _, ok := h.AgentAPIAddr("node-1"); ok {
		t.Fatal("retired offline node exposes an agent api address")
	}
}
