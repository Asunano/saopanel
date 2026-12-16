package bff

// The P8-3 wire test: a fake agent dials the real nodehub /agent/tunnel, and a
// real bff.Client calls it through TunnelTransport. It proves the frame mapping
// end to end: authentication, REQUEST/BODY/END out, RESPONSE/BODY/END in, cancel
// and the loopback fallback when no tunnel is live.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

// TestTunnelWireGet drives one buffered GET through the real endpoint.
func TestTunnelWireGet(t *testing.T) {
	f := newTunnelWire(t)
	source := http.Header{}
	source.Set("If-None-Match", `"inv:7"`)
	source.Set("X-Approval-Token", "browser-supplied")
	source.Set("Cookie", "leak")
	ctx := WithRequestID(context.Background(), "req-wire-1")
	done := make(chan wireResult, 1)
	go func() {
		resp, err := f.client.Do(ctx, "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
			RawQuery: "fresh=1", Header: source,
		})
		done <- wireResult{resp: resp, err: err}
	}()

	req := readAgentFrame(t, f.agent)
	meta, err := req.ParseRequest()
	if err != nil || meta.Method != http.MethodGet || meta.Path != "/v1/inventory" || meta.Query != "fresh=1" {
		t.Fatalf("REQUEST = %+v/%+v", req, meta)
	}
	headers := headerMap(meta.Headers)
	if headers["Authorization"] != "" {
		t.Fatalf("Authorization = %q, want no panel credential on the tunnel", headers["Authorization"])
	}
	if headers["X-Request-Id"] != "req-wire-1" || headers["If-None-Match"] != `"inv:7"` {
		t.Fatalf("forwarded headers = %+v", headers)
	}
	if headers["Cookie"] != "" || headers["X-Approval-Token"] != "" {
		t.Fatalf("untrusted headers crossed: %+v", headers)
	}
	if end := readAgentFrame(t, f.agent); end.Type != tunnel.TypeEnd || end.Flags != tunnel.FlagRequestBody {
		t.Fatalf("request END = %+v", end)
	}
	writeAgentFrame(t, f.agent, responseFrame(t, req.StreamID, tunnel.ResponseMeta{
		Status: 200, BodyLen: 5,
		Headers: []tunnel.Header{
			{Name: "ETag", Values: []string{`"inv:7"`}},
			{Name: "Content-Type", Values: []string{"application/json"}},
		},
	}))
	writeAgentFrame(t, f.agent, bodyFrame(t, req.StreamID, tunnel.PhaseResponse, []byte("hello")))
	writeAgentFrame(t, f.agent, endFrame(t, req.StreamID, tunnel.PhaseResponse))

	res := <-done
	if res.err != nil {
		t.Fatalf("Do: %v", res.err)
	}
	if res.resp.Status != 200 || string(res.resp.Body) != "hello" || res.resp.ETag != `"inv:7"` {
		t.Fatalf("response = %+v", res.resp)
	}
}

func headerMap(headers []tunnel.Header) map[string]string {
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		if len(h.Values) > 0 {
			out[h.Name] = h.Values[0]
		}
	}
	return out
}

// TestTunnelWirePostStreaming proves a 200 KiB upload crosses as multiple BODY
// frames and the agent's answer comes back intact.
func TestTunnelWirePostStreaming(t *testing.T) {
	f := newTunnelWire(t)
	upload := bytes.Repeat([]byte("x"), 200<<10)
	done := make(chan wireResult, 1)
	go func() {
		resp, err := f.client.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPost, NodeID: "node-1", Path: "/v1/files/upload", BodyBytes: upload,
		})
		done <- wireResult{resp: resp, err: err}
	}()

	req := readAgentFrame(t, f.agent)
	meta, err := req.ParseRequest()
	if err != nil || meta.BodyLen != int64(len(upload)) {
		t.Fatalf("REQUEST metadata = %+v, %v", meta, err)
	}
	var got []byte
	frames := 0
	for {
		frame := readAgentFrame(t, f.agent)
		if frame.Type == tunnel.TypeEnd {
			break
		}
		if frame.Type != tunnel.TypeBody || frame.Flags != tunnel.FlagRequestBody {
			t.Fatalf("frame = %+v, want request BODY", frame)
		}
		got = append(got, frame.Payload...)
		frames++
	}
	if frames < 2 || !bytes.Equal(got, upload) {
		t.Fatalf("body = %d bytes in %d frames, want %d in >=2", len(got), frames, len(upload))
	}
	payload := []byte(`{"ok":true}`)
	writeAgentFrame(t, f.agent, responseFrame(t, req.StreamID, tunnel.ResponseMeta{
		Status: 201, BodyLen: int64(len(payload)),
	}))
	writeAgentFrame(t, f.agent, bodyFrame(t, req.StreamID, tunnel.PhaseResponse, payload))
	writeAgentFrame(t, f.agent, endFrame(t, req.StreamID, tunnel.PhaseResponse))

	res := <-done
	if res.err != nil || res.resp.Status != 201 || !bytes.Equal(res.resp.Body, payload) {
		t.Fatalf("response = %+v, %v", res.resp, res.err)
	}
}

// TestTunnelWireResponseStreaming: the first SSE chunk reaches the caller before
// the agent has finished, which a buffering transport could not do.
func TestTunnelWireResponseStreaming(t *testing.T) {
	f := newTunnelWire(t)
	release := make(chan struct{})
	agentErr := make(chan error, 1)
	go func() { agentErr <- serveStreamingAgent(f.agent, release) }()

	resp, err := f.client.Stream(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/logs/tail/stream",
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("response = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "id: 1") {
		t.Fatalf("first chunk = %q, %v", line, err)
	}
	close(release)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || !strings.Contains(string(rest), "id: 2") {
		t.Fatalf("rest = %q, %v", rest, err)
	}
	if err := <-agentErr; err != nil {
		t.Fatalf("agent side: %v", err)
	}
}

// TestTunnelWireCancel: a cancelled call sends CANCEL and the caller gets the
// transport-unavailable class, exactly as a cancelled loopback call does.
func TestTunnelWireCancel(t *testing.T) {
	f := newTunnelWire(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.client.Do(ctx, "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodGet, NodeID: "node-1", Path: "/v1/logs/tail",
		})
		done <- err
	}()
	req := readAgentFrame(t, f.agent)
	if end := readAgentFrame(t, f.agent); end.Type != tunnel.TypeEnd {
		t.Fatalf("request END = %+v", end)
	}
	cancel()
	got := readAgentFrame(t, f.agent)
	if got.Type != tunnel.TypeCancel || got.StreamID != req.StreamID {
		t.Fatalf("frame = %+v, want CANCEL for %s", got, req.StreamID)
	}
	if err := <-done; !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
}

// TestTunnelWireDisconnected503: without a live tunnel the node falls back to
// loopback, and an unreachable loopback agent is the documented 503.
func TestTunnelWireDisconnected503(t *testing.T) {
	f := newTunnelWire(t)
	f.agent.Close()
	deadline := time.Now().Add(3 * time.Second)
	for f.hub.TunnelLive("node-1") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.hub.TunnelLive("node-1") {
		t.Fatal("tunnel still live after the agent closed")
	}
	_, err := f.client.Do(context.Background(), "http://127.0.0.1:1", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
}

// TestTunnelWireNodeIDMismatch: a call for another node never reaches this
// node's tunnel; it falls back to loopback and fails as unavailable.
func TestTunnelWireNodeIDMismatch(t *testing.T) {
	f := newTunnelWire(t)
	_, err := f.client.Do(context.Background(), "http://127.0.0.1:1", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-2", Path: "/v1/inventory",
	})
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
	_ = f.agent.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, _, err := f.agent.ReadMessage(); err == nil {
		t.Fatal("node-1 tunnel received a request addressed to node-2")
	}
}

// TestTunnelWireInvalidToken: the endpoint refuses the dial before any frame.
func TestTunnelWireInvalidToken(t *testing.T) {
	f := newTunnelWire(t)
	url := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/agent/tunnel"
	conn, resp, err := websocket.DefaultDialer.Dial(url,
		http.Header{"Authorization": {"Bearer nct_" + strings.Repeat("A", 43)}})
	if err == nil {
		conn.Close()
		t.Fatal("unknown credential opened a tunnel")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %v, want 401", resp)
	}
	if f.nct == "" {
		t.Fatal("fixture has no node credential")
	}
}
