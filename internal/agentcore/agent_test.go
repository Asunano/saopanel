package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// fixtureProc writes a minimal /proc tree so the collector is tested against
// known numbers instead of the machine the test runs on.
func fixtureProc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"cpuinfo": "processor\t: 0\nmodel name\t: Test CPU\ncpu MHz\t\t: 2400.000\n" +
			"processor\t: 1\nmodel name\t: Test CPU\ncpu MHz\t\t: 2600.000\n",
		"meminfo": "MemTotal:        1000000 kB\nMemFree:          100000 kB\nMemAvailable:     400000 kB\n",
		"loadavg": "0.50 0.40 0.30 2/123 4567\n",
		"uptime":  "12345.67 999.00\n",
		"stat":    "cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0 0 0\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollectorSnapshotFromProc(t *testing.T) {
	c := NewCollector(fixtureProc(t))
	snap := c.Snapshot()

	if snap.CPU.Cores != 2 || snap.CPU.Model != "Test CPU" {
		t.Fatalf("cpu = %+v, want 2 cores of Test CPU", snap.CPU)
	}
	if snap.CPU.MHz != 2500 {
		t.Fatalf("mhz = %v, want average 2500", snap.CPU.MHz)
	}
	// The first read only anchors the window: there is no delta yet, so the
	// collector must say so instead of inventing a number.
	if !snap.CPU.WarmingUp || snap.CPU.UsagePct != 0 {
		t.Fatalf("first sample = %+v, want warming_up with no percentage", snap.CPU)
	}
	if snap.Mem.TotalKB != 1000000 || snap.Mem.AvailableKB != 400000 || snap.Mem.UsedKB != 600000 {
		t.Fatalf("mem = %+v", snap.Mem)
	}
	if snap.Mem.UsedPct != 60 {
		t.Fatalf("mem pct = %v, want 60", snap.Mem.UsedPct)
	}
	if snap.Load.One != 0.5 || snap.Load.Procs != 2 {
		t.Fatalf("load = %+v", snap.Load)
	}
	if snap.UptimeSec != 12345 {
		t.Fatalf("uptime = %d, want 12345", snap.UptimeSec)
	}
}

func TestCollectorCPUWindow(t *testing.T) {
	dir := fixtureProc(t)
	c := NewCollector(dir)
	base := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return base }

	if got := c.Snapshot().CPU; !got.WarmingUp {
		t.Fatalf("first sample must be warming_up, got %+v", got)
	}

	// 2s later: still inside the 5s window. The anchor must not move.
	c.now = func() time.Time { return base.Add(2 * time.Second) }
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  400 0 250 1350 0 0 0 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := c.Snapshot().CPU; !got.WarmingUp || got.UsagePct != 0 {
		t.Fatalf("2s sample must stay warming_up, got %+v", got)
	}

	// 6s after the anchor: busy 150→650, total 1000→2000.
	c.now = func() time.Time { return base.Add(6 * time.Second) }
	got := c.Snapshot().CPU
	if got.WarmingUp {
		t.Fatalf("6s sample must be measured, got %+v", got)
	}
	// delta busy = 500, delta total = 1000 → 50%.
	if got.UsagePct != 50 {
		t.Fatalf("usage = %v, want 50", got.UsagePct)
	}
}

func TestMemGuardReleasesOnlyOverBudget(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var rss int64 = 3 << 20
	g := newMemGuard(false)
	g.now = func() time.Time { return now }
	g.rss = func() int64 { return rss }
	g.lastActive = now

	if released, _ := g.afterHeartbeat(); released {
		t.Fatal("under budget: no release expected")
	}

	rss = 9 << 20
	if released, _ := g.afterHeartbeat(); !released {
		t.Fatal("over budget: release expected")
	}

	// Immediately after a release the guard is silent even if still over.
	now = now.Add(time.Minute)
	if released, _ := g.afterHeartbeat(); released {
		t.Fatal("second release inside the 5min gap")
	}

	now = now.Add(5 * time.Minute)
	if released, _ := g.afterHeartbeat(); !released {
		t.Fatal("after the gap a new release is allowed")
	}

	// Tiny profile: idle release even under budget, after 10 minutes without
	// a tool call.
	rss = 2 << 20
	tiny := newMemGuard(true)
	tiny.now = func() time.Time { return now }
	tiny.rss = func() int64 { return rss }
	tiny.lastActive = now
	if released, _ := tiny.afterHeartbeat(); released {
		t.Fatal("tiny: fresh activity must not trigger a release")
	}
	now = now.Add(11 * time.Minute)
	if released, _ := tiny.afterHeartbeat(); !released {
		t.Fatal("tiny: idle >10min must release the heap")
	}
}

func TestCollectorMissingProcDegrades(t *testing.T) {
	c := NewCollector(filepath.Join(t.TempDir(), "does-not-exist"))
	snap := c.Snapshot()
	if snap.CPU.Cores != 0 || snap.Mem.TotalKB != 0 {
		t.Fatalf("missing /proc must degrade to zero values, got %+v / %+v", snap.CPU, snap.Mem)
	}
}

// TestAgentHandshakeAndToolCall drives a real WebSocket pair and asserts the
// three M0-3 contract points: token in the header (never the URL), a full
// snapshot right after welcome, and host.info answered from /proc.
func TestAgentHandshakeAndToolCall(t *testing.T) {
	type result struct {
		auth  string
		query string
		conn  *websocket.Conn
		err   error
	}
	accepted := make(chan result, 1)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		accepted <- result{auth: r.Header.Get("Authorization"), query: r.URL.RawQuery, conn: conn, err: err}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent, err := New(Options{
		Server:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		Token:     "s3cr3t",
		DataDir:   t.TempDir(),
		ProcRoot:  fixtureProc(t),
		Heartbeat: 50 * time.Millisecond,
		Version:   "test",
	})
	if err != nil {
		t.Fatal(err)
	}

	runErr := make(chan error, 1)
	go func() { runErr <- agent.Run(ctx) }()

	var res result
	select {
	case res = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("agent never dialled")
	}
	if res.err != nil {
		t.Fatalf("upgrade: %v", res.err)
	}
	defer res.conn.Close()

	if res.auth != "Bearer s3cr3t" {
		t.Fatalf("Authorization = %q, want bearer header", res.auth)
	}
	if res.query != "" {
		t.Fatalf("token must never travel in the URL, got query %q", res.query)
	}

	// hello
	var hello protocol.Frame
	res.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := res.conn.ReadJSON(&hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if hello.Type != protocol.TypeHello || hello.Hello == nil || hello.Hello.NodeID == "" {
		t.Fatalf("first frame = %+v, want hello with node id", hello.Type)
	}
	if hello.Hello.Protocol != protocol.Version || hello.Hello.AgentVersion != "test" {
		t.Fatalf("hello = %+v", hello.Hello)
	}

	// welcome → the agent must immediately push a full snapshot
	if err := res.conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID: hello.Hello.NodeID, HeartbeatSec: 0,
	}}); err != nil {
		t.Fatal(err)
	}
	snap := readUntil(t, res.conn, protocol.TypeSnapshot, 5*time.Second)
	if snap.Snapshot.CPU.Cores != 2 || snap.Snapshot.Mem.TotalKB != 1000000 {
		t.Fatalf("snapshot after welcome = %+v", snap.Snapshot)
	}

	// panel asks for host.info; the agent answers from /proc
	if err := res.conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolCall, ID: "r1", ToolCall: &protocol.ToolCall{
		Tool: "host.info",
	}}); err != nil {
		t.Fatal(err)
	}
	got := readUntil(t, res.conn, protocol.TypeToolResult, 5*time.Second)
	if got.ID != "r1" {
		t.Fatalf("result id = %q, want r1", got.ID)
	}
	if got.ToolResult == nil || !got.ToolResult.OK {
		t.Fatalf("result = %+v", got.ToolResult)
	}
	var out protocol.Snapshot
	if err := json.Unmarshal(got.ToolResult.Data, &out); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if out.Mem.TotalKB != 1000000 {
		t.Fatalf("host.info mem = %+v", out.Mem)
	}

	// unknown tool is refused with a code the panel understands
	if err := res.conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolCall, ID: "r2", ToolCall: &protocol.ToolCall{
		Tool: "shell.exec",
	}}); err != nil {
		t.Fatal(err)
	}
	bad := readUntil(t, res.conn, protocol.TypeToolResult, 5*time.Second)
	if bad.ToolResult == nil || bad.ToolResult.OK || bad.ToolResult.Code != "tool_not_found" {
		t.Fatalf("unknown tool result = %+v", bad.ToolResult)
	}

	// shutdown is clean: Run returns as soon as ctx is cancelled
	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned %v, want nil on cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

// TestAgentReconnectsWithBackoff proves the link comes back on its own after a
// drop, and that the node id is stable across reconnects.
func TestAgentReconnectsWithBackoff(t *testing.T) {
	accepted := make(chan *websocket.Conn, 4)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent, err := New(Options{
		Server:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		Token:     "t",
		DataDir:   t.TempDir(),
		ProcRoot:  fixtureProc(t),
		Heartbeat: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	go agent.Run(ctx)

	// First connection: handshake, then drop it from the panel side.
	first := <-accepted
	hello1 := readUntil(t, first, protocol.TypeHello, 5*time.Second)
	first.Close()

	// The agent must come back by itself (first backoff is 0.5–1s).
	var second *websocket.Conn
	select {
	case second = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not reconnect")
	}
	defer second.Close()

	hello2 := readUntil(t, second, protocol.TypeHello, 5*time.Second)
	if hello1.Hello.NodeID != hello2.Hello.NodeID {
		t.Fatalf("node id changed across reconnect: %q → %q", hello1.Hello.NodeID, hello2.Hello.NodeID)
	}
}

func TestJitterStaysInsideEnvelope(t *testing.T) {
	cases := []time.Duration{minBackoff, 2 * time.Second, 16 * time.Second, maxBackoff}
	for _, d := range cases {
		for i := 0; i < 50; i++ {
			got := jitter(d)
			if got < d/2 || got > d {
				t.Fatalf("jitter(%s) = %s, want within [%s, %s]", d, got, d/2, d)
			}
		}
	}
	if jitter(0) != minBackoff {
		t.Fatalf("jitter(0) = %s, want %s", jitter(0), minBackoff)
	}
}

// readUntil returns the first frame of the wanted type, skipping the heartbeat
// and snapshot chatter that runs concurrently.
func readUntil(t *testing.T, conn *websocket.Conn, want string, timeout time.Duration) protocol.Frame {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			t.Fatalf("set deadline: %v", err)
		}
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("waiting for %q: %v", want, err)
		}
		if f.Type == want {
			return f
		}
	}
}

// TestPingKeepsQuietLinkAlive is the regression for the M0-5 soak finding: a
// node that only receives pings must not hit its 40s read deadline. gorilla
// handles control frames inside ReadJSON, so without a ping handler that
// extends the deadline the agent reconnected every ~41s.
func TestPingKeepsQuietLinkAlive(t *testing.T) {
	accepted := make(chan *websocket.Conn, 4)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent, err := New(Options{
		Server:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		Token:     "t",
		DataDir:   t.TempDir(),
		ProcRoot:  fixtureProc(t),
		Heartbeat: time.Hour, // no data frames: only pings keep the link alive
		ReadIdle:  250 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = agent.Run(ctx) }()

	var conn *websocket.Conn
	select {
	case conn = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("agent never dialled")
	}
	defer conn.Close()
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID: "n1", HeartbeatSec: 3600,
	}}); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tk := time.NewTicker(50 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
					return
				}
			}
		}
	}()

	// 4x the read deadline: without deadline renewal the agent would have
	// timed out and dialled again by now.
	time.Sleep(time.Second)
	select {
	case <-accepted:
		t.Fatal("agent reconnected: ping did not extend the read deadline")
	default:
	}
}
