package agentcore

// Test fixtures for the P8-2 agent tunnel: a fake panel endpoint (httptest +
// gorilla upgrader), a fixture that runs a TunnelClient against it, and the
// frame helpers both test files share. No real panel, no real agent server: the
// proxy target is always an httptest handler.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

const (
	testNodeToken       = "node-token-abc"
	testLocalAdminToken = "local-admin-token-xyz"
)

// fakeTunnelPanel is a panel endpoint double. It enforces the handshake this
// client must produce: exact path /agent/tunnel, no query (the token is never
// in the URL) and the node bearer header.
type fakeTunnelPanel struct {
	t        *testing.T
	srv      *httptest.Server
	wantAuth string
	authFail atomic.Int64
	conns    chan *websocket.Conn
}

func newFakeTunnelPanel(t *testing.T, token string) *fakeTunnelPanel {
	t.Helper()
	p := &fakeTunnelPanel{
		t:        t,
		wantAuth: token,
		conns:    make(chan *websocket.Conn, 8),
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != tunnelAgentSuffix+tunnelRouteSuffix {
			t.Errorf("tunnel dial path = %q, want %q", r.URL.Path, tunnelAgentSuffix+tunnelRouteSuffix)
			http.NotFound(w, r)
			return
		}
		if r.URL.RawQuery != "" {
			t.Errorf("tunnel dial carried a query: %q", r.URL.RawQuery)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+p.wantAuth {
			p.authFail.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		p.conns <- conn
	}))
	t.Cleanup(p.srv.Close)
	return p
}

// wsBase is the ws:// form of the test server, with no /agent suffix.
func (p *fakeTunnelPanel) wsBase() string {
	return "ws" + strings.TrimPrefix(p.srv.URL, "http")
}

func (p *fakeTunnelPanel) accept(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case conn := <-p.conns:
		return conn
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel client never dialled")
		return nil
	}
}

// tunnelFixture is one running client, its accepted panel connection and a
// loopback target the tunnel proxies to.
type tunnelFixture struct {
	t     *testing.T
	panel *fakeTunnelPanel
	api   *httptest.Server
	conn  *websocket.Conn
	done  chan error
}

func newTunnelFixture(t *testing.T, target http.Handler, tune func(*TunnelOptions)) *tunnelFixture {
	t.Helper()
	f := &tunnelFixture{t: t, panel: newFakeTunnelPanel(t, testNodeToken)}
	f.api = httptest.NewServer(target)
	t.Cleanup(f.api.Close)

	opts := TunnelOptions{
		Server:   f.panel.wsBase() + tunnelAgentSuffix,
		Token:    testNodeToken,
		APIAddr:  f.api.URL,
		APIToken: func() (string, error) { return testLocalAdminToken, nil },
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if tune != nil {
		tune(&opts)
	}
	client, err := NewTunnelClient(opts)
	if err != nil {
		t.Fatalf("new tunnel client: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.done = make(chan error, 1)
	go func() { f.done <- client.Run(ctx) }()
	f.conn = f.panel.accept(t)
	t.Cleanup(func() {
		cancel()
		f.conn.Close()
		select {
		case err := <-f.done:
			if err != nil {
				t.Errorf("tunnel run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("tunnel run did not stop")
		}
	})
	return f
}

func (f *tunnelFixture) send(frame tunnel.Frame) {
	f.t.Helper()
	var buf bytes.Buffer
	if err := tunnel.NewEncoder(&buf).WriteFrame(frame); err != nil {
		f.t.Fatalf("encode frame: %v", err)
	}
	f.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := f.conn.WriteMessage(websocket.BinaryMessage, buf.Bytes()); err != nil {
		f.t.Fatalf("write frame: %v", err)
	}
}

// readFrame decodes exactly one frame from one message.
func (f *tunnelFixture) readFrame(timeout time.Duration) tunnel.Frame {
	f.t.Helper()
	frame, err := f.readFrameErr(timeout)
	if err != nil {
		f.t.Fatalf("read frame: %v", err)
	}
	return frame
}

func (f *tunnelFixture) readFrameErr(timeout time.Duration) (tunnel.Frame, error) {
	f.t.Helper()
	f.conn.SetReadDeadline(time.Now().Add(timeout))
	_, data, err := f.conn.ReadMessage()
	if err != nil {
		return tunnel.Frame{}, err
	}
	return tunnel.NewDecoder(bytes.NewReader(data)).ReadFrame()
}

// expect reads the next frame and requires its type.
func (f *tunnelFixture) expect(want tunnel.FrameType, timeout time.Duration) tunnel.Frame {
	f.t.Helper()
	frame := f.readFrame(timeout)
	if frame.Type != want {
		f.t.Fatalf("frame = %s, want %s (%+v)", frame.Type, want, frame)
	}
	return frame
}

// expectError reads frames until the stream's ERROR and returns its metadata.
func (f *tunnelFixture) expectError(id tunnel.StreamID, timeout time.Duration) tunnel.ErrorMeta {
	f.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		frame, err := f.readFrameErr(time.Until(deadline))
		if err != nil {
			f.t.Fatalf("waiting for ERROR %s: %v", id, err)
		}
		if frame.Type != tunnel.TypeError || frame.StreamID != id {
			continue
		}
		meta, err := frame.ParseError()
		if err != nil {
			f.t.Fatalf("parse ERROR: %v", err)
		}
		return meta
	}
	f.t.Fatalf("no ERROR for stream %s", id)
	return tunnel.ErrorMeta{}
}

// requestFrame builds a validated REQUEST frame.
func requestFrame(t *testing.T, id tunnel.StreamID, method, path, query string,
	headers []tunnel.Header, bodyLen int64) tunnel.Frame {
	t.Helper()
	frame, err := tunnel.RequestFrame(id, tunnel.RequestMeta{
		Method: method, Path: path, Query: query, Headers: headers, BodyLen: bodyLen,
	})
	if err != nil {
		t.Fatalf("build REQUEST %s: %v", id, err)
	}
	return frame
}

// openRequest sends REQUEST + END for a body-less call.
func (f *tunnelFixture) openRequest(id tunnel.StreamID, method, path, query string, headers []tunnel.Header) {
	f.t.Helper()
	f.send(requestFrame(f.t, id, method, path, query, headers, 0))
	end, err := tunnel.EndFrame(id, tunnel.PhaseRequest)
	if err != nil {
		f.t.Fatalf("build request END: %v", err)
	}
	f.send(end)
}

// expectFullResponse reads RESPONSE, one BODY and END and returns them.
func (f *tunnelFixture) expectFullResponse(id tunnel.StreamID) (tunnel.ResponseMeta, []byte) {
	f.t.Helper()
	respFrame := f.expect(tunnel.TypeResponse, 5*time.Second)
	if respFrame.StreamID != id {
		f.t.Fatalf("RESPONSE stream = %s, want %s", respFrame.StreamID, id)
	}
	meta, err := respFrame.ParseResponse()
	if err != nil {
		f.t.Fatalf("parse RESPONSE: %v", err)
	}
	var body []byte
	for {
		frame := f.readFrame(5 * time.Second)
		if frame.StreamID != id {
			f.t.Fatalf("frame stream = %s, want %s", frame.StreamID, id)
		}
		switch frame.Type {
		case tunnel.TypeBody:
			body = append(body, frame.Payload...)
		case tunnel.TypeEnd:
			return meta, body
		default:
			f.t.Fatalf("unexpected %s in response body", frame.Type)
		}
	}
}
