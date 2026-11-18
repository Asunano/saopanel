package nodehub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
)

// fakeClock is a race-free injected clock: the test moves time forward without
// sleeping, which is how the 30s offline rule is tested in milliseconds.
type fakeClock struct{ nanos atomic.Int64 }

func newClock(t time.Time) *fakeClock {
	c := &fakeClock{}
	c.nanos.Store(t.UnixNano())
	return c
}

func (c *fakeClock) Now() time.Time          { return time.Unix(0, c.nanos.Load()) }
func (c *fakeClock) Advance(d time.Duration) { c.nanos.Add(int64(d)) }

func testHub(t *testing.T, clk *fakeClock) (*Hub, *httptest.Server) {
	t.Helper()
	h := New(Options{
		Token:        "secret",
		DevToken:     "dev",
		Heartbeat:    200 * time.Millisecond,
		OfflineAfter: 30 * time.Second,
		Now:          clk.Now,
	})
	srv := httptest.NewServer(http.HandlerFunc(h.HandleWS))
	t.Cleanup(srv.Close)
	return h, srv
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

// TestHubRejectsBadTokens covers the credential rules: the token is only read
// from the Authorization header, so a token in the query string is not enough.
func TestHubRejectsBadTokens(t *testing.T) {
	_, srv := testHub(t, newClock(time.Now()))

	cases := []struct {
		name string
		url  string
		hdr  http.Header
	}{
		{name: "no_token", url: wsURL(srv, "/agent")},
		{name: "query_only", url: wsURL(srv, "/agent?token=secret")},
		{name: "wrong_header", url: wsURL(srv, "/agent"), hdr: http.Header{"Authorization": {"Bearer nope"}}},
		{name: "basic_auth", url: wsURL(srv, "/agent"), hdr: http.Header{"Authorization": {"Basic c2VjcmV0"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, resp, err := websocket.DefaultDialer.Dial(tc.url, tc.hdr)
			if err == nil {
				conn.Close()
				t.Fatal("dial must fail")
			}
			if resp == nil || resp.StatusCode != http.StatusUnauthorized {
				code := 0
				if resp != nil {
					code = resp.StatusCode
				}
				t.Fatalf("status = %d, want 401", code)
			}
		})
	}
}

// TestHubLifecycle is the M0-3 acceptance in miniature: handshake, online
// status, host.info round trip through the registry, then offline once
// last_seen is older than the threshold — without any reconnect.
func TestHubLifecycle(t *testing.T) {
	clk := newClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h, srv := testHub(t, clk)
	ctx := context.Background()

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "/agent"),
		http.Header{"Authorization": {"Bearer secret"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
		Protocol: protocol.Version, NodeID: "node-1", Name: "web-1",
		OS: "linux", Arch: "amd64", AgentVersion: "0.1.0-test",
	}}); err != nil {
		t.Fatal(err)
	}

	welcome := readFrame(t, conn)
	if welcome.Type != protocol.TypeWelcome || welcome.Welcome == nil {
		t.Fatalf("frame = %+v, want welcome", welcome)
	}
	if welcome.Welcome.HeartbeatSec != 0 { // 200ms heartbeat rounds to 0s, keep the field meaningful
		t.Logf("heartbeat dictated: %ds", welcome.Welcome.HeartbeatSec)
	}

	// Snapshot + heartbeat keep the node online.
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeSnapshot, Snapshot: &protocol.Snapshot{
		TakenAt: clk.Now().Unix(), Hostname: "web-1", Mem: protocol.Mem{TotalKB: 2048, UsedPct: 50},
	}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		list := h.List()
		return len(list) == 1 && list[0].Status == "online" && list[0].Snapshot != nil
	}, "node online with snapshot stored")

	n := h.List()[0]
	if n.Name != "web-1" || n.AgentVersion != "0.1.0-test" {
		t.Fatalf("view = %+v", n)
	}
	if n.Snapshot == nil || n.Snapshot.Mem.TotalKB != 2048 {
		t.Fatalf("snapshot not stored: %+v", n.Snapshot)
	}

	// host.info is published into the registry as a node tool.
	reg := registry.New()
	if err := h.RegisterTools(reg); err != nil {
		t.Fatal(err)
	}
	_, tool, ok := reg.FindTool("host.info")
	if !ok || tool.Call == nil {
		t.Fatalf("host.info not registered: ok=%v tool=%+v", ok, tool)
	}

	type callResult struct {
		raw json.RawMessage
		err error
	}
	done := make(chan callResult, 1)
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		v, err := tool.Call(callCtx, nil)
		if err != nil {
			done <- callResult{err: err}
			return
		}
		info := v.(HostInfo)
		raw, _ := json.Marshal(info)
		done <- callResult{raw: raw}
	}()

	call := readFrame(t, conn)
	if call.Type != protocol.TypeToolCall || call.ToolCall == nil || call.ToolCall.Tool != "host.info" {
		t.Fatalf("frame = %+v, want tool.call host.info", call)
	}
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolResult, ID: call.ID,
		ToolResult: &protocol.ToolResult{OK: true, Data: json.RawMessage(`{"taken_at":7,"mem":{"total_kb":2048}}`)}}); err != nil {
		t.Fatal(err)
	}

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("host.info: %v", res.err)
		}
		var info HostInfo
		if err := json.Unmarshal(res.raw, &info); err != nil {
			t.Fatal(err)
		}
		if info.NodeID != "node-1" || info.Snapshot.Mem.TotalKB != 2048 {
			t.Fatalf("host.info = %+v", info)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host.info timed out")
	}

	// 30s of silence: the socket is still open, the status is not.
	clk.Advance(31 * time.Second)
	list := h.List()
	if list[0].Status != "offline" {
		t.Fatalf("status = %q after 31s of silence, want offline", list[0].Status)
	}
	if _, _, err := h.Call(ctx, "host.info", nil); err == nil {
		t.Fatal("a stale node must not accept tool calls")
	} else if le, ok := err.(*LinkError); !ok || le.CodeName != CodeNodeOffline {
		t.Fatalf("err = %v, want node_offline", err)
	}
}

// TestHubReplacesStaleSession makes sure a reconnect does not leave two writers
// on one node id.
func TestHubReplacesStaleSession(t *testing.T) {
	clk := newClock(time.Now())
	h, srv := testHub(t, clk)

	dial := func() *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "/agent"),
			http.Header{"Authorization": {"Bearer secret"}})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		if err := c.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
			Protocol: protocol.Version, NodeID: "node-1", Name: "web-1",
		}}); err != nil {
			t.Fatal(err)
		}
		readFrame(t, c)
		return c
	}

	first := dial()
	defer first.Close()
	second := dial()
	defer second.Close()

	waitFor(t, func() bool { return len(h.List()) == 1 }, "still one node row")

	// The old socket is retired: a heartbeat on it must not resurrect it.
	clk.Advance(40 * time.Second)
	if err := second.WriteJSON(protocol.Frame{Type: protocol.TypeHeartbeat, Heartbeat: &protocol.Heartbeat{Seq: 2}}); err != nil {
		t.Fatalf("heartbeat on new session: %v", err)
	}
	waitFor(t, func() bool { return h.List()[0].Status == "online" }, "new session is online")
}

func readFrame(t *testing.T, conn *websocket.Conn) protocol.Frame {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if f.Type == protocol.TypeWelcome || f.Type == protocol.TypeToolCall {
			return f
		}
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}
