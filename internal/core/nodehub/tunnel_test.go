package nodehub

// The /agent/tunnel door: credential binding, one live tunnel per node,
// replacement on reconnect, request/response framing, cancel and the protocol
// violations that must close a connection instead of misattributing bytes.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

func newTunnelTest(t *testing.T) (*TunnelHub, *Registry, *httptest.Server) {
	t.Helper()
	reg, _, _ := newTestRegistry(t)
	if _, err := reg.Create(context.Background(), CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatalf("create node: %v", err)
	}
	hub := NewTunnelHub(TunnelOptions{
		Logger: testLogger(), Registry: reg, PingEvery: 200 * time.Millisecond,
	})
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleTunnel))
	t.Cleanup(srv.Close)
	return hub, reg, srv
}

func dialTunnel(t *testing.T, srv *httptest.Server, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return websocket.DefaultDialer.Dial(wsURL(srv, "/agent/tunnel"),
		http.Header{"Authorization": {"Bearer " + token}})
}

func mustDialTunnel(t *testing.T, srv *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	conn, resp, err := dialTunnel(t, srv, token)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial tunnel: %v (status %d)", err, code)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func readTunnelFrame(t *testing.T, conn *websocket.Conn) tunnel.Frame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read tunnel frame: %v", err)
	}
	f, err := tunnel.NewDecoder(bytes.NewReader(data)).ReadFrame()
	if err != nil {
		t.Fatalf("decode tunnel frame: %v", err)
	}
	return f
}

func writeTunnelFrame(t *testing.T, conn *websocket.Conn, f tunnel.Frame) {
	t.Helper()
	var buf bytes.Buffer
	if err := tunnel.NewEncoder(&buf).WriteFrame(f); err != nil {
		t.Fatalf("encode tunnel frame: %v", err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := conn.WriteMessage(websocket.BinaryMessage, buf.Bytes()); err != nil {
		t.Fatalf("write tunnel frame: %v", err)
	}
}

func tunnelCredential(t *testing.T, reg *Registry) string {
	t.Helper()
	token, _ := mustCredential(t, reg, "node-1")
	return token
}

// TestTunnelRejectsInvalidCredential proves every refusal happens before the
// upgrade: no token, the panel-wide token, a malformed nct_ and an unknown one.
func TestTunnelRejectsInvalidCredential(t *testing.T) {
	_, reg, srv := newTunnelTest(t)
	token := tunnelCredential(t, reg)
	unknown := "nct_" + strings.Repeat("A", 43)

	cases := []struct {
		name  string
		token string
	}{
		{"missing", ""},
		{"panel token", "secret"},
		{"malformed", "nct_short"},
		{"unknown", unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, resp, err := dialTunnel(t, srv, tc.token)
			if err == nil {
				conn.Close()
				t.Fatal("dial succeeded, want 401")
			}
			if resp == nil || resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %v, want 401", resp)
			}
		})
	}
	t.Run("token in query", func(t *testing.T) {
		url := wsURL(srv, "/agent/tunnel") + "?token=" + token
		conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
		if err == nil {
			conn.Close()
			t.Fatal("token in the URL opened a tunnel")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %v, want 401", resp)
		}
	})
	t.Run("revoked", func(t *testing.T) {
		if err := reg.RevokeCredentials(context.Background(), "node-1"); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		conn, resp, err := dialTunnel(t, srv, token)
		if err == nil {
			conn.Close()
			t.Fatal("revoked credential opened a tunnel")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %v, want 401", resp)
		}
	})
}

// TestTunnelRejectsRetiredNode: a live credential row does not make a retired
// node reachable; the rows table is the lifecycle authority.
func TestTunnelRejectsRetiredNode(t *testing.T) {
	_, reg, srv := newTunnelTest(t)
	token := tunnelCredential(t, reg)
	if err := reg.MarkNodeStatus(context.Background(), "node-1", NodeStatusRetired); err != nil {
		t.Fatalf("retire: %v", err)
	}
	conn, resp, err := dialTunnel(t, srv, token)
	if err == nil {
		conn.Close()
		t.Fatal("retired node opened a tunnel")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %v, want 401", resp)
	}
}

// TestTunnelBindsNodeAndServesGet drives one GET end to end: REQUEST/END out,
// RESPONSE/BODY/END in, and OpenTunnel scoped to the credential's node.
func TestTunnelBindsNodeAndServesGet(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "node-1 tunnel live")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := hub.OpenTunnel(ctx, "node-2", tunnel.RequestMeta{Method: "GET", Path: "/v1/inventory"}); !errors.Is(err, ErrTunnelUnavailable) {
		t.Fatalf("other node err = %v, want ErrTunnelUnavailable", err)
	}

	st, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{
		Method: "GET", Path: "/v1/inventory", Query: "fresh=1",
		Headers: []tunnel.Header{{Name: "X-Request-Id", Values: []string{"req-1"}}},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st.StartBody(nil)

	req := readTunnelFrame(t, agent)
	meta, err := req.ParseRequest()
	if err != nil || req.Type != tunnel.TypeRequest || meta.Method != "GET" || meta.Path != "/v1/inventory" {
		t.Fatalf("REQUEST = %+v/%+v", req, meta)
	}
	if meta.Query != "fresh=1" || meta.BodyLen != 0 || len(meta.Headers) != 1 ||
		meta.Headers[0].Name != "X-Request-Id" || meta.Headers[0].Values[0] != "req-1" {
		t.Fatalf("REQUEST metadata = %+v", meta)
	}
	if end := readTunnelFrame(t, agent); end.Type != tunnel.TypeEnd || end.Flags != tunnel.FlagRequestBody {
		t.Fatalf("request END = %+v", end)
	}
	writeTunnelFrame(t, agent, tunnelResponse(t, req.StreamID,
		tunnel.ResponseMeta{Status: 200, BodyLen: 5, Headers: []tunnel.Header{{Name: "ETag", Values: []string{`"v1"`}}}}))
	writeTunnelFrame(t, agent, tunnelBody(t, req.StreamID, tunnel.PhaseResponse, []byte("hello")))
	writeTunnelFrame(t, agent, tunnelEnd(t, req.StreamID, tunnel.PhaseResponse))

	respMeta, err := st.AwaitResponse()
	if err != nil {
		t.Fatalf("await: %v", err)
	}
	body, err := io.ReadAll(st.Body())
	if err != nil || string(body) != "hello" {
		t.Fatalf("body = %q, %v", body, err)
	}
	st.Close()
	if respMeta.Status != 200 || respMeta.BodyLen != 5 {
		t.Fatalf("RESPONSE = %+v", respMeta)
	}
}

// The frame builders below turn a construction error into a test failure; the
// tunnel package's (Frame, error) pair cannot be passed through a helper.

func tunnelResponse(t *testing.T, id tunnel.StreamID, meta tunnel.ResponseMeta) tunnel.Frame {
	t.Helper()
	f, err := tunnel.ResponseFrame(id, meta)
	if err != nil {
		t.Fatalf("build RESPONSE: %v", err)
	}
	return f
}

func tunnelBody(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase, chunk []byte) tunnel.Frame {
	t.Helper()
	f, err := tunnel.BodyFrame(id, phase, chunk)
	if err != nil {
		t.Fatalf("build BODY: %v", err)
	}
	return f
}

func tunnelEnd(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase) tunnel.Frame {
	t.Helper()
	f, err := tunnel.EndFrame(id, phase)
	if err != nil {
		t.Fatalf("build END: %v", err)
	}
	return f
}

// TestTunnelStreamsPostBody proves the request body crosses as many BODY frames
// rather than one buffered blob, and that the agent's 201 comes back.
func TestTunnelStreamsPostBody(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel live")

	upload := bytes.Repeat([]byte("x"), 200<<10)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{
		Method: "POST", Path: "/v1/files/upload", BodyLen: int64(len(upload)),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st.StartBody(bytes.NewReader(upload))

	req := readTunnelFrame(t, agent)
	var got []byte
	frames := 0
	for {
		f := readTunnelFrame(t, agent)
		if f.Type == tunnel.TypeEnd {
			break
		}
		if f.Type != tunnel.TypeBody || f.Flags != tunnel.FlagRequestBody {
			t.Fatalf("frame = %+v, want request BODY", f)
		}
		got = append(got, f.Payload...)
		frames++
	}
	if frames < 2 || !bytes.Equal(got, upload) {
		t.Fatalf("body = %d bytes in %d frames, want %d in >=2", len(got), frames, len(upload))
	}
	writeTunnelFrame(t, agent, tunnelResponse(t, req.StreamID, tunnel.ResponseMeta{Status: 201}))
	writeTunnelFrame(t, agent, tunnelEnd(t, req.StreamID, tunnel.PhaseResponse))

	respMeta, err := st.AwaitResponse()
	if err != nil || respMeta.Status != 201 {
		t.Fatalf("response = %+v, %v", respMeta, err)
	}
	st.Close()
}

// TestTunnelReconnectReplacesTunnel: a second dial for the same node replaces the
// first socket, and calls go to the new one.
func TestTunnelReconnectReplacesTunnel(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	token := tunnelCredential(t, reg)
	first := mustDialTunnel(t, srv, token)
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "first tunnel live")

	second := mustDialTunnel(t, srv, token)
	waitFor(t, func() bool {
		_ = first.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		_, _, err := first.ReadMessage()
		return err != nil
	}, "first tunnel closed")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{Method: "GET", Path: "/v1/health"})
	if err != nil {
		t.Fatalf("open after reconnect: %v", err)
	}
	st.StartBody(nil)
	req := readTunnelFrame(t, second)
	readTunnelFrame(t, second) // END
	writeTunnelFrame(t, second, tunnelResponse(t, req.StreamID, tunnel.ResponseMeta{Status: 200}))
	writeTunnelFrame(t, second, tunnelEnd(t, req.StreamID, tunnel.PhaseResponse))
	if _, err := st.AwaitResponse(); err != nil {
		t.Fatalf("await on the replacement: %v", err)
	}
	st.Close()
}

// TestTunnelCancelFromCaller: abandoning a stream sends CANCEL, and a late
// response for it is dropped instead of closing the whole connection.
func TestTunnelCancelFromCaller(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel live")

	ctx, cancel := context.WithCancel(context.Background())
	st, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{Method: "GET", Path: "/v1/logs/tail"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st.StartBody(nil)
	req := readTunnelFrame(t, agent)
	readTunnelFrame(t, agent) // END

	cancel()
	if f := readTunnelFrame(t, agent); f.Type != tunnel.TypeCancel || f.StreamID != req.StreamID {
		t.Fatalf("frame = %+v, want CANCEL for %s", f, req.StreamID)
	}
	if _, err := st.AwaitResponse(); err == nil {
		t.Fatal("AwaitResponse succeeded after cancel")
	}
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel survived cancel")
}

// TestTunnelProtocolViolationCloses: a RESPONSE for a stream the panel never
// opened is a protocol violation, not something to route.
func TestTunnelProtocolViolationCloses(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel live")

	writeTunnelFrame(t, agent, tunnelResponse(t, "ghost", tunnel.ResponseMeta{Status: 200}))
	waitFor(t, func() bool { return !hub.TunnelLive("node-1") }, "violating tunnel closed")
}

// TestTunnelStreamLimit: the per-connection concurrency bound refuses a second
// stream rather than queueing it forever.
func TestTunnelStreamLimit(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	if _, err := reg.Create(context.Background(), CreateInput{NodeID: "node-1"}); err != nil {
		t.Fatal(err)
	}
	hub := NewTunnelHub(TunnelOptions{Logger: testLogger(), Registry: reg, MaxStreams: 1})
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleTunnel))
	t.Cleanup(srv.Close)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel live")

	ctx := context.Background()
	if _, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{Method: "GET", Path: "/v1/health"}); err != nil {
		t.Fatalf("first stream: %v", err)
	}
	if _, err := hub.OpenTunnel(ctx, "node-1", tunnel.RequestMeta{Method: "GET", Path: "/v1/health"}); !errors.Is(err, ErrTunnelBusy) {
		t.Fatalf("second stream err = %v, want ErrTunnelBusy", err)
	}
	agent.Close()
}

// TestDropNodeClosesTunnel: the control-plane retire/revoke path closes the data
// plane too, so a revoked node loses both doors.
func TestDropNodeClosesTunnel(t *testing.T) {
	hub, reg, srv := newTunnelTest(t)
	agent := mustDialTunnel(t, srv, tunnelCredential(t, reg))
	waitFor(t, func() bool { return hub.TunnelLive("node-1") }, "tunnel live")

	control := New(Options{Logger: testLogger(), Registry: reg, Tunnels: hub})
	control.DropNode("node-1")
	waitFor(t, func() bool { return !hub.TunnelLive("node-1") }, "tunnel closed by DropNode")
	_ = agent.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := agent.ReadMessage(); err == nil {
		t.Fatal("agent socket survived DropNode")
	}
}
