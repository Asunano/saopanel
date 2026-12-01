package terminal

// The panel bridge enforces the same two limits as the node: idle activity
// keeps a session alive, the total lifetime does not move. These tests use
// shortened Deps values; production stays at ten and thirty minutes.

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func readUntilExit(t *testing.T, conn *websocket.Conn) serverFrame {
	t.Helper()
	for {
		f := readFrame(t, conn)
		if f.Type == "exit" {
			return f
		}
	}
}

func pumpWSInput(conn *websocket.Conn, every time.Duration, stop <-chan struct{}) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	data := base64.StdEncoding.EncodeToString([]byte(" "))
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			if err := conn.WriteJSON(clientFrame{Type: "input", Data: data}); err != nil {
				return
			}
		}
	}
}

func openPlainSession(t *testing.T, m *Module) (*websocket.Conn, func()) {
	t.Helper()
	admin := roleServer(m, "admin")
	tk := postTicket(t, admin.URL, "sess")
	conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess")
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	if f := readFrame(t, conn); f.Type != "opened" {
		conn.Close()
		admin.Close()
		t.Fatalf("opened = %#v", f)
	}
	return conn, func() { conn.Close(); admin.Close() }
}

func TestLifetimeTimerClosesBrowserSession(t *testing.T) {
	peer := newFakePeer("t1", "n1")
	m := New(Deps{Idle: 150 * time.Millisecond, Lifetime: 600 * time.Millisecond})
	m.SetDialer(&fakeDialer{node: "n1", peers: []*fakePeer{peer}})
	conn, closeAll := openPlainSession(t, m)
	defer closeAll()

	stop := make(chan struct{})
	go pumpWSInput(conn, 50*time.Millisecond, stop)
	start := time.Now()
	exit := readUntilExit(t, conn)
	close(stop)
	if exit.Reason != "lifetime_timeout" {
		t.Fatalf("exit = %#v, want lifetime_timeout", exit)
	}
	if elapsed := time.Since(start); elapsed < 450*time.Millisecond {
		t.Fatalf("lifetime fired at %v while idle was only 150ms", elapsed)
	}
}

func TestActivityResetsBrowserIdleTimer(t *testing.T) {
	peer := newFakePeer("t1", "n1")
	m := New(Deps{Idle: 150 * time.Millisecond, Lifetime: 5 * time.Second})
	m.SetDialer(&fakeDialer{node: "n1", peers: []*fakePeer{peer}})
	conn, closeAll := openPlainSession(t, m)
	defer closeAll()

	stop := make(chan struct{})
	go func() {
		time.Sleep(450 * time.Millisecond)
		close(stop)
	}()
	go pumpWSInput(conn, 60*time.Millisecond, stop)

	start := time.Now()
	exit := readUntilExit(t, conn)
	if elapsed := time.Since(start); elapsed < 350*time.Millisecond {
		t.Fatalf("idle fired at %v while input was active", elapsed)
	}
	if exit.Reason != "idle_timeout" {
		t.Fatalf("exit = %#v, want idle_timeout", exit)
	}
}
