package nodehub

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

func TestCallNodeStrictRouting(t *testing.T) {
	h, srv := testHub(t, newClock(time.Now()))
	first, _ := dialNode(t, srv, "node-1", "web-1")
	defer first.Close()
	second, _ := dialNode(t, srv, "node-2", "web-2")
	defer second.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both nodes registered")

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		id, raw, err := h.CallNode(ctx, "node-1", "host.info", nil)
		if err != nil {
			done <- err
			return
		}
		if id != "node-1" || string(raw) != `{"ok":true}` {
			done <- &LinkError{CodeName: "internal", Msg: "wrong node or payload"}
			return
		}
		done <- nil
	}()

	frame := readFrame(t, first)
	if frame.Type != protocol.TypeToolCall || frame.ToolCall == nil || frame.ToolCall.Tool != "host.info" {
		t.Fatalf("frame = %+v, want tool.call on node-1", frame)
	}
	if err := first.WriteJSON(protocol.Frame{Type: protocol.TypeToolResult, ID: frame.ID,
		ToolResult: &protocol.ToolResult{OK: true, Data: json.RawMessage(`{"ok":true}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("CallNode: %v", err)
	}
}

func TestCallNodeUnknownAndOffline(t *testing.T) {
	clk := newClock(time.Now())
	h, srv := testHub(t, clk)
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()

	if _, _, err := h.CallNode(context.Background(), "ghost", "host.info", nil); errorCode(err) != protocol.CodeNodeNotFound {
		t.Fatalf("unknown code = %q, want %q (%v)", errorCode(err), protocol.CodeNodeNotFound, err)
	}
	clk.Advance(31 * time.Second)
	if _, _, err := h.CallNode(context.Background(), "node-1", "host.info", nil); errorCode(err) != CodeNodeOffline {
		t.Fatalf("offline code = %q, want %q (%v)", errorCode(err), CodeNodeOffline, err)
	}
}

func TestCallUsesContextNode(t *testing.T) {
	h, srv := testHub(t, newClock(time.Now()))
	first, _ := dialNode(t, srv, "node-1", "web-1")
	defer first.Close()
	second, _ := dialNode(t, srv, "node-2", "web-2")
	defer second.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both nodes registered")

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(WithNodeID(context.Background(), "node-2"), 3*time.Second)
		defer cancel()
		id, _, err := h.Call(ctx, "host.info", nil)
		if err == nil && id != "node-2" {
			err = &LinkError{CodeName: "internal", Msg: "context selected " + id}
		}
		done <- err
	}()
	frame := readFrame(t, second)
	if err := second.WriteJSON(protocol.Frame{Type: protocol.TypeToolResult, ID: frame.ID,
		ToolResult: &protocol.ToolResult{OK: true, Data: json.RawMessage(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Call with context node: %v", err)
	}
}

func TestCallNodeConcurrentSessions(t *testing.T) {
	h, srv := testHub(t, newClock(time.Now()))
	first, _ := dialNode(t, srv, "node-1", "web-1")
	defer first.Close()
	second, _ := dialNode(t, srv, "node-2", "web-2")
	defer second.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both nodes registered")

	done := make(chan error, 2)
	call := func(node string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		id, _, err := h.CallNode(ctx, node, "host.info", nil)
		if err == nil && id != node {
			err = &LinkError{CodeName: "internal", Msg: "selected " + id}
		}
		done <- err
	}
	go call("node-1")
	go call("node-2")

	for _, conn := range []*websocket.Conn{first, second} {
		frame := readFrame(t, conn)
		if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolResult, ID: frame.ID,
			ToolResult: &protocol.ToolResult{OK: true, Data: json.RawMessage(`{}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent CallNode: %v", err)
		}
	}
}

// TestCallUsesHomeNode: a module that knows nothing about nodes (docker, redis,
// site) still lands on the home node instead of the freshest one.
func TestCallUsesHomeNode(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	h, srv := registryHub(t, reg, newClock(time.Now()))
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()
	waitFor(t, func() bool { id, ok := h.HomeNodeID(); return ok && id == "node-1" }, "home node")

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		id, raw, err := h.Call(ctx, "host.info", nil)
		if err != nil {
			done <- err
			return
		}
		if id != "node-1" || string(raw) != `{"ok":true}` {
			done <- &LinkError{CodeName: "internal", Msg: "wrong node or payload: " + id}
			return
		}
		done <- nil
	}()

	frame := readFrame(t, conn)
	if frame.Type != protocol.TypeToolCall || frame.ToolCall == nil || frame.ToolCall.Tool != "host.info" {
		t.Fatalf("frame = %+v, want tool.call on the home node", frame)
	}
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolResult, ID: frame.ID,
		ToolResult: &protocol.ToolResult{OK: true, Data: json.RawMessage(`{"ok":true}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Call: %v", err)
	}
}

// TestCallWithoutHomeRefusesFreshest: two nodes are online, so the old pick()
// would have chosen one. Without a home the call is node_required — a write
// path must not guess, however many agents are connected.
func TestCallWithoutHomeRefusesFreshest(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	for _, id := range []string{"node-1", "node-2"} {
		if _, err := reg.Create(ctx, CreateInput{NodeID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	h, srv := registryHub(t, reg, newClock(time.Now()))
	first, _ := dialNode(t, srv, "node-1", "web-1")
	defer first.Close()
	second, _ := dialNode(t, srv, "node-2", "web-2")
	defer second.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both nodes registered")

	if !h.Online() {
		t.Fatal("Online should see the two connected agents")
	}
	if _, ok := h.HomeNodeID(); ok {
		t.Fatal("two nodes must not auto-select a home")
	}
	if _, _, err := h.Call(ctx, "host.info", nil); errorCode(err) != CodeNodeRequired {
		t.Fatalf("code = %q, want %q (%v)", errorCode(err), CodeNodeRequired, err)
	}
}

// TestCallHomeOfflineIsNodeOffline: a home the registry knows is offline, not
// unknown — both before its first connection in this process and after it goes
// silent. CallNode keeps answering node_not_found for an unregistered id.
func TestCallHomeOfflineIsNodeOffline(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetHome(ctx, "node-1"); err != nil {
		t.Fatal(err)
	}
	clk := newClock(time.Now())
	h, srv := registryHub(t, reg, clk)

	if _, _, err := h.Call(ctx, "host.info", nil); errorCode(err) != CodeNodeOffline {
		t.Fatalf("never-connected home: code = %q, want %q (%v)", errorCode(err), CodeNodeOffline, err)
	}

	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()
	waitFor(t, func() bool { return len(h.List()) == 1 && h.List()[0].Status == "online" }, "node online")
	clk.Advance(31 * time.Second)
	if _, _, err := h.Call(ctx, "host.info", nil); errorCode(err) != CodeNodeOffline {
		t.Fatalf("stale home: code = %q, want %q (%v)", errorCode(err), CodeNodeOffline, err)
	}
	// The strict node id still answers "unknown" rather than "offline".
	if _, _, err := h.CallNode(ctx, "ghost", "host.info", nil); errorCode(err) != protocol.CodeNodeNotFound {
		t.Fatalf("unknown node: code = %q, want %q", errorCode(err), protocol.CodeNodeNotFound)
	}
}

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	if coded, ok := err.(interface{ Code() string }); ok {
		return coded.Code()
	}
	return ""
}
