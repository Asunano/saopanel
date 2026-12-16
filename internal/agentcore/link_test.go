package agentcore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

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
	go pingEvery(conn, 50*time.Millisecond, stop)

	// 4x the read deadline: without deadline renewal the agent would have
	// timed out and dialled again by now.
	time.Sleep(time.Second)
	select {
	case <-accepted:
		t.Fatal("agent reconnected: ping did not extend the read deadline")
	default:
	}
}

// pingEvery sends WebSocket pings until stop is closed, mimicking the panel.
func pingEvery(conn *websocket.Conn, every time.Duration, stop <-chan struct{}) {
	tk := time.NewTicker(every)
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
}

// TestHelloReportsHostnameAndAPIAddr pins the two additive P1 fields. An old
// panel ignores them; a new one no longer has to shell out to `hostname` or
// guess which loopback port the HTTP API took.
func TestHelloReportsHostnameAndAPIAddr(t *testing.T) {
	l := newAgentLink(t, Options{Version: "test", APIAddr: "http://127.0.0.1:7443"})
	defer l.stop()

	if l.hello.Hello == nil {
		t.Fatal("hello has no payload")
	}
	want, _ := os.Hostname()
	if want == "" {
		want = "unknown"
	}
	if got := l.hello.Hello.Hostname; got != want {
		t.Fatalf("hello.hostname = %q, want %q", got, want)
	}
	if got := l.hello.Hello.APIAddr; got != "http://127.0.0.1:7443" {
		t.Fatalf("hello.api_addr = %q", got)
	}
	// The protocol version must not move for an additive field: an older panel
	// has to keep accepting this agent.
	if l.hello.Hello.Protocol != protocol.Version {
		t.Fatalf("hello.protocol = %d, want %d", l.hello.Hello.Protocol, protocol.Version)
	}
}

// TestAgentAPIAddrPrecedence: the constructor value is a default, the listener's
// real bound address wins once Start has run.
func TestAgentAPIAddrPrecedence(t *testing.T) {
	a := &Agent{opts: Options{APIAddr: "http://127.0.0.1:7443"}}
	if got := a.APIAddr(); got != "http://127.0.0.1:7443" {
		t.Fatalf("default APIAddr = %q", got)
	}
	a.SetAPIAddr("http://127.0.0.1:17443")
	if got := a.APIAddr(); got != "http://127.0.0.1:17443" {
		t.Fatalf("bound APIAddr = %q", got)
	}
	if got := (&Agent{}).APIAddr(); got != "" {
		t.Fatalf("disabled APIAddr = %q, want empty", got)
	}
}
