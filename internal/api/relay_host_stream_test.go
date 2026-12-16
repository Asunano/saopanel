package api

// P8-4b2b Host-based streaming: an SSE log tail must reach the browser frame by
// frame and a WebSocket upgrade must survive the Host dispatcher. Both go
// through httputil.ReverseProxy; these tests keep a future transport change
// from silently buffering or breaking them.

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRelayHostStreamsSSE(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	var release sync.Once
	gate := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-gate
		_, _ = io.WriteString(w, "data: two\n\n")
	}))
	defer func() { release.Do(func() { close(gate) }) }()
	defer upstream.Close()
	enableHostRelay(t, h, admin, "n1", testRelayHost, upstream.URL)

	master := httptest.NewServer(h)
	defer master.Close()

	req, err := http.NewRequest(http.MethodGet, master.URL+"/logs/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testRelayHost
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream dial: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("stream Content-Type = %q", ct)
	}

	assertStreamFrames(t, resp.Body, func() { release.Do(func() { close(gate) }) })
}

// assertStreamFrames proves the first frame crossed the proxy while the
// upstream stream was still open; a buffering proxy would hang here instead.
func assertStreamFrames(t *testing.T, body io.Reader, release func()) {
	t.Helper()
	lines := make(chan string, 8)
	go func() {
		br := bufio.NewReader(body)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			lines <- strings.TrimSpace(line)
		}
	}()

	if first := nextStreamLine(t, lines); first != "data: one" {
		t.Fatalf("first frame = %q", first)
	}
	release()
	for {
		line := nextStreamLine(t, lines)
		if line == "data: two" {
			return
		}
		if line != "" {
			t.Fatalf("unexpected SSE line = %q", line)
		}
	}
}

func nextStreamLine(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case line := <-lines:
		return line
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a streamed line")
		return ""
	}
}

func assertWSEcho(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	kind, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if kind != websocket.TextMessage || string(msg) != "ping" {
		t.Fatalf("echo = %d %q", kind, msg)
	}
}

func TestRelayHostWebSocketUpgrade(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var pathMu sync.Mutex
	paths := make([]string, 0, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathMu.Lock()
		paths = append(paths, r.URL.Path)
		pathMu.Unlock()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(kind, msg); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()
	enableHostRelay(t, h, admin, "n1", testRelayHost, upstream.URL)

	master := httptest.NewServer(h)
	defer master.Close()
	masterAddr := master.Listener.Addr().String()
	dialer := websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, masterAddr)
		},
	}
	conn, resp, err := dialer.Dial("ws://"+testRelayHost+"/ws", nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("relay websocket dial: %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("relay websocket dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	assertWSEcho(t, conn)
	pathMu.Lock()
	defer pathMu.Unlock()
	if len(paths) != 1 || paths[0] != "/ws" {
		t.Fatalf("upstream websocket path = %v, want /ws", paths)
	}
}
