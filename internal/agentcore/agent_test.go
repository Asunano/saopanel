package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// agentLink is a live agent connected to a test WebSocket server. The three
// link tests share it so each one only contains its own assertions.
type agentLink struct {
	agent    *Agent
	conn     *websocket.Conn
	hello    protocol.Frame
	auth     string
	query    string
	runErr   chan error
	cancel   context.CancelFunc
	srv      *httptest.Server
	t        *testing.T
	accepted chan acceptedConn
}

type acceptedConn struct {
	auth  string
	query string
	conn  *websocket.Conn
	err   error
}

func newAgentLink(t *testing.T, o Options) *agentLink {
	t.Helper()
	l := &agentLink{t: t, accepted: make(chan acceptedConn, 4), runErr: make(chan error, 1)}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		l.accepted <- acceptedConn{auth: r.Header.Get("Authorization"), query: r.URL.RawQuery, conn: conn, err: err}
	}))

	o.Server = "ws" + strings.TrimPrefix(l.srv.URL, "http")
	if o.ProcRoot == "" {
		o.ProcRoot = fixtureProc(t)
	}
	if o.DataDir == "" {
		o.DataDir = t.TempDir()
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = 50 * time.Millisecond
	}
	agent, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	l.agent = agent
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	go func() { l.runErr <- agent.Run(ctx) }()

	select {
	case res := <-l.accepted:
		if res.err != nil {
			t.Fatalf("upgrade: %v", res.err)
		}
		l.conn, l.auth, l.query = res.conn, res.auth, res.query
	case <-time.After(5 * time.Second):
		t.Fatal("agent never dialled")
	}
	l.hello = readUntil(t, l.conn, protocol.TypeHello, 5*time.Second)
	return l
}

// welcome answers the hello so the agent leaves its handshake state.
func (l *agentLink) welcome(heartbeatSec, sampleSec int) {
	l.welcomeWith(heartbeatSec, sampleSec, "")
}

// welcomeWith also carries the one-time credential the enrollment path issues.
func (l *agentLink) welcomeWith(heartbeatSec, sampleSec int, credential string) {
	l.t.Helper()
	if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID: l.hello.Hello.NodeID, HeartbeatSec: heartbeatSec, SampleSec: sampleSec,
		Credential: credential,
	}}); err != nil {
		l.t.Fatal(err)
	}
}

// stop cancels the agent and asserts Run returns nil.
func (l *agentLink) stop() {
	l.t.Helper()
	l.cancel()
	l.conn.Close()
	l.srv.Close()
	select {
	case err := <-l.runErr:
		if err != nil {
			l.t.Fatalf("Run returned %v, want nil on cancel", err)
		}
	case <-time.After(5 * time.Second):
		l.t.Fatal("Run did not stop after cancel")
	}
}

// TestAgentHandshake drives a real WebSocket pair and asserts the M0-3
// contract points: token in the header (never the URL), and a full snapshot
// right after welcome.
func TestAgentHandshake(t *testing.T) {
	l := newAgentLink(t, Options{Token: "s3cr3t", Version: "test"})
	defer l.stop()

	if l.auth != "Bearer s3cr3t" {
		t.Fatalf("Authorization = %q, want bearer header", l.auth)
	}
	if l.query != "" {
		t.Fatalf("token must never travel in the URL, got query %q", l.query)
	}
	if l.hello.Hello == nil || l.hello.Hello.NodeID == "" {
		t.Fatalf("first frame = %+v, want hello with node id", l.hello.Type)
	}
	if l.hello.Hello.Protocol != protocol.Version || l.hello.Hello.AgentVersion != "test" {
		t.Fatalf("hello = %+v", l.hello.Hello)
	}

	l.welcome(0, 0)
	snap := readUntil(t, l.conn, protocol.TypeSnapshot, 5*time.Second)
	if snap.Snapshot.CPU.Cores != 2 || snap.Snapshot.Mem.TotalKB != 1000000 {
		t.Fatalf("snapshot after welcome = %+v", snap.Snapshot)
	}
}

// TestAgentAnswersHostInfo is the tool-call half: host.info is answered from
// /proc, an unknown tool is refused with a code the panel understands.
func TestAgentAnswersHostInfo(t *testing.T) {
	l := newAgentLink(t, Options{Token: "t", Version: "test"})
	defer l.stop()
	l.welcome(0, 0)

	if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolCall, ID: "r1", ToolCall: &protocol.ToolCall{
		Tool: "host.info",
	}}); err != nil {
		t.Fatal(err)
	}
	got := readUntil(t, l.conn, protocol.TypeToolResult, 5*time.Second)
	if got.ID != "r1" || got.ToolResult == nil || !got.ToolResult.OK {
		t.Fatalf("result = %+v", got.ToolResult)
	}
	var out protocol.Snapshot
	if err := json.Unmarshal(got.ToolResult.Data, &out); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if out.Mem.TotalKB != 1000000 {
		t.Fatalf("host.info mem = %+v", out.Mem)
	}

	if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeToolCall, ID: "r2", ToolCall: &protocol.ToolCall{
		Tool: "shell.exec",
	}}); err != nil {
		t.Fatal(err)
	}
	bad := readUntil(t, l.conn, protocol.TypeToolResult, 5*time.Second)
	if bad.ToolResult == nil || bad.ToolResult.OK || bad.ToolResult.Code != "tool_not_found" {
		t.Fatalf("unknown tool result = %+v", bad.ToolResult)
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
