package bff

// The tunnel transport's contract without a socket: request encoding, the
// loopback fallback, and the mapping from a stream failure to the BFF's error
// classes. The wire itself is covered in tunnel_wire_test.go.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"saopanel/internal/tunnel"
	"saopanel/pkg/approvaltoken"
)

// fakeTunnelHub records what the transport asked for and answers with one
// canned stream or error.
type fakeTunnelHub struct {
	live     map[string]bool
	required map[string]bool
	nodeID   string
	meta     tunnel.RequestMeta
	opens    int
	stream   TunnelStream
	err      error
}

func (h *fakeTunnelHub) TunnelLive(nodeID string) bool { return h.live[nodeID] }

func (h *fakeTunnelHub) TunnelRequired(nodeID string) bool { return h.required[nodeID] }

func (h *fakeTunnelHub) OpenTunnel(_ context.Context, nodeID string, meta tunnel.RequestMeta) (TunnelStream, error) {
	h.opens++
	h.nodeID, h.meta = nodeID, meta
	if h.err != nil {
		return nil, h.err
	}
	return h.stream, nil
}

// fakeTunnelStream answers with canned metadata and body, recording what it was
// handed.
type fakeTunnelStream struct {
	respMeta tunnel.ResponseMeta
	respErr  error
	body     []byte
	bodyR    *io.PipeReader
	started  []byte
	closed   bool
}

func (s *fakeTunnelStream) StartBody(r io.Reader) {
	if r == nil {
		return
	}
	s.started, _ = io.ReadAll(r)
}

func (s *fakeTunnelStream) AwaitResponse() (tunnel.ResponseMeta, error) {
	return s.respMeta, s.respErr
}

func (s *fakeTunnelStream) Body() io.ReadCloser {
	if s.bodyR != nil {
		return s.bodyR
	}
	return io.NopCloser(bytes.NewReader(s.body))
}

func (s *fakeTunnelStream) Close() { s.closed = true }

// codedFailure is the shape a nodehub tunnelError exposes without importing
// that package: a wire code the transport maps to its own error class.
type codedFailure struct{ code string }

func (e codedFailure) Error() string { return "coded: " + e.code }

func (e codedFailure) TunnelCode() string { return e.code }

func useTunnelClient(t *testing.T, hub TunnelHub) *Client {
	t.Helper()
	c := New(writeToken(t, "token-tunnel", 0o600), testLogger())
	c.UseTunnel(hub)
	return c
}

// TestUseTunnelKeepsLoopbackFallback: installing the tunnel must share the
// client's credential state and keep a loopback transport behind it.
func TestUseTunnelKeepsLoopbackFallback(t *testing.T) {
	c := New(writeToken(t, "token-tunnel", 0o600), testLogger())
	hub := &fakeTunnelHub{live: map[string]bool{}}
	c.UseTunnel(hub)

	tt, ok := c.transport.(*TunnelTransport)
	if !ok {
		t.Fatalf("transport = %T, want *TunnelTransport", c.transport)
	}
	if tt.creds != c.creds {
		t.Fatal("tunnel transport does not share the client's credentials")
	}
	if tt.fallback == nil {
		t.Fatal("tunnel transport has no loopback fallback")
	}
	if _, ok := tt.fallback.(*LoopbackTransport); !ok {
		t.Fatalf("fallback = %T, want *LoopbackTransport", tt.fallback)
	}

	c.UseTunnel(nil)
	if _, ok := c.transport.(*TunnelTransport); !ok {
		t.Fatal("UseTunnel(nil) replaced the data plane")
	}
}

// TestTunnelTransportFallsBackWithoutTunnel: a node with no live tunnel takes
// the untouched loopback path, exactly as before P8-3.
func TestTunnelTransportFallsBackWithoutTunnel(t *testing.T) {
	fake := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	hub := &fakeTunnelHub{live: map[string]bool{}}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, fake)

	resp, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if hub.opens != 0 || fake.nodeID != "node-1" {
		t.Fatalf("hub opens = %d, fallback node = %q", hub.opens, fake.nodeID)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("response = %+v", resp)
	}
}

// TestTunnelTransportEncodesGet covers method/path/query, the absence of a
// panel Authorization header, the forwarded allow-list and the response fields
// the BFF copies.
func TestTunnelTransportEncodesGet(t *testing.T) {
	stream := &fakeTunnelStream{
		respMeta: tunnel.ResponseMeta{Status: 304, Headers: []tunnel.Header{
			{Name: "ETag", Values: []string{`"inv:7"`}},
			{Name: "Content-Type", Values: []string{"application/json"}},
			{Name: "Retry-After", Values: []string{"3"}},
		}},
	}
	hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: stream}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, &fakeTransport{})

	h := http.Header{}
	h.Set("If-None-Match", `"inv:7"`)
	h.Set("X-Approval-Token", "browser-supplied")
	h.Set("Cookie", "leak")
	ctx := WithRequestID(context.Background(), "req-tunnel-1")
	resp, err := tt.Do(ctx, "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
		RawQuery: "?fresh=1", Header: h,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	meta := hub.meta
	if meta.Method != http.MethodGet || meta.Path != "/v1/inventory" || meta.Query != "fresh=1" {
		t.Fatalf("REQUEST metadata = %+v", meta)
	}
	if meta.BodyLen != 0 {
		t.Fatalf("BodyLen = %d, want 0", meta.BodyLen)
	}
	got := make(map[string]string, len(meta.Headers))
	for _, hv := range meta.Headers {
		got[hv.Name] = hv.Values[0]
	}
	if got["Authorization"] != "" {
		t.Fatalf("tunnel request carried an Authorization header: %+v", got)
	}
	if got["X-Request-Id"] != "req-tunnel-1" {
		t.Fatalf("headers = %+v", got)
	}
	if got["If-None-Match"] != `"inv:7"` || got["Cookie"] != "" {
		t.Fatalf("forwarded headers = %+v", got)
	}
	if _, ok := got["X-Approval-Token"]; ok {
		t.Fatalf("browser approval token leaked: %+v", got)
	}
	if resp.Status != 304 || resp.ETag != `"inv:7"` || resp.ContentType != "application/json" || resp.RetryAfter != "3" {
		t.Fatalf("response = %+v", resp)
	}
	if !stream.closed {
		t.Fatal("stream was not closed after the call")
	}
}

// TestTunnelTransportStreamsPostBody: BodyBytes cross as a declared-length
// request body, and the reader handed to the stream is the exact bytes.
func TestTunnelTransportStreamsPostBody(t *testing.T) {
	stream := &fakeTunnelStream{respMeta: tunnel.ResponseMeta{Status: 201}}
	hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: stream}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, &fakeTransport{})

	body := []byte(`{"root":"/srv/s1"}`)
	if _, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodPost, NodeID: "node-1", Path: "/v1/files/write", BodyBytes: body,
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if hub.meta.BodyLen != int64(len(body)) || !bytes.Equal(stream.started, body) {
		t.Fatalf("BodyLen = %d, body = %q", hub.meta.BodyLen, stream.started)
	}
}

// TestTunnelTransportUnavailable: a live tunnel that cannot open a stream (or a
// disconnect between the check and the open) is 503, never a loopback retry that
// could reach the wrong machine.
func TestTunnelTransportUnavailable(t *testing.T) {
	fakeFallback := &fakeTransport{resp: Response{Status: http.StatusOK}}
	for name, hubErr := range map[string]error{
		"disconnected": errors.New("no live tunnel"),
		"busy":         codedFailure{code: "stream_limit"},
	} {
		t.Run(name, func(t *testing.T) {
			hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, err: hubErr}
			tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, fakeFallback)
			if _, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
				Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
			}); !errors.Is(err, ErrAgentAPIUnavailable) {
				t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
			}
			if fakeFallback.nodeID != "" {
				t.Fatal("a live tunnel fell back to loopback")
			}
		})
	}
}

// TestTunnelTransportMapsStreamFailures: the wire code decides the error class,
// so an idle stream, a dead connection and an oversized body stay distinct.
func TestTunnelTransportMapsStreamFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"idle", codedFailure{code: "idle_timeout"}, ErrUpstreamTimeout},
		{"total", codedFailure{code: "total_timeout"}, ErrUpstreamTimeout},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), ErrUpstreamTimeout},
		{"body", codedFailure{code: "body_too_large"}, ErrResponseTooLarge},
		{"closed", codedFailure{code: "tunnel_closed"}, ErrAgentAPIUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream := &fakeTunnelStream{respErr: tc.err}
			hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: stream}
			tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, &fakeTransport{})
			_, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
				Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory",
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestTunnelTransportRejectsOversizeResponse keeps the 4 MiB bound at the tunnel
// path: the body is discarded, not buffered past the limit.
func TestTunnelTransportRejectsOversizeResponse(t *testing.T) {
	stream := &fakeTunnelStream{
		respMeta: tunnel.ResponseMeta{Status: 200, BodyLen: int64(MaxResponseBytes + 1)},
		body:     bytes.Repeat([]byte("x"), MaxResponseBytes+1),
	}
	hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: stream}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, &fakeTransport{})
	if _, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/v1/files/download",
	}); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}

// TestTunnelTransportRejectsBadPath: the request contract is checked before the
// tunnel is opened, exactly as the loopback transport checks it.
func TestTunnelTransportRejectsBadPath(t *testing.T) {
	hub := &fakeTunnelHub{live: map[string]bool{"node-1": true}, stream: &fakeTunnelStream{}}
	tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)), testLogger(), hub, &fakeTransport{})
	_, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "node-1", Path: "/api/nodes",
	})
	if !errors.Is(err, ErrRequestInvalid) || hub.opens != 0 {
		t.Fatalf("err = %v, opens = %d", err, hub.opens)
	}
}

// TestTunnelApprovalHeaderMatchesLoopback: the tunnel mints the same approval
// claim the loopback transport would mint for the same call, so an agent's
// verifier cannot tell which transport carried the write.
func TestTunnelApprovalHeaderMatchesLoopback(t *testing.T) {
	key := newPanelKey(t)
	body := []byte(`{"root":"/srv/s1"}`)
	pr := ProxyRequest{
		Method: http.MethodPut, NodeID: "n1", Path: "/v1/sites/s1",
		RawQuery: "?dry_run=1", BodyBytes: body,
		Approval: &ApprovalRequest{NodeID: "n1", Tool: ApprovalToolSitesUpdate, Actor: "alice"},
	}
	stream := &fakeTunnelStream{respMeta: tunnel.ResponseMeta{Status: 200}}
	hub := &fakeTunnelHub{live: map[string]bool{"n1": true}, stream: stream}
	c := New(writeToken(t, "token-tunnel", 0o600), testLogger())
	c.SetSigner(key)
	c.UseTunnel(hub)
	if _, err := c.Do(context.Background(), "", pr); err != nil {
		t.Fatalf("tunnel Do: %v", err)
	}
	token := ""
	for _, h := range hub.meta.Headers {
		if h.Name == "X-Approval-Token" && len(h.Values) > 0 {
			token = h.Values[0]
		}
	}
	if token == "" {
		t.Fatalf("no approval header in %+v", hub.meta.Headers)
	}
	loopback, err := outboundRequest(context.Background(), "http://127.0.0.1:7443",
		pr.Method, pr.Path, "token-tunnel", pr)
	if err != nil {
		t.Fatalf("loopback request: %v", err)
	}
	want := approvaltoken.ArgsHash(loopback.Method, loopback.URL.RequestURI(), body)
	verifyApproval(t, key, token, ApprovalToolSitesUpdate, "alice", want)
}
