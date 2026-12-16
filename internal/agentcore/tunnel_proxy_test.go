package agentcore

// Proxy tests: one fake panel drives REQUEST/BODY/END at the client and reads
// the RESPONSE/BODY/END it sends back. The proxy target is a local httptest
// handler standing in for the agent API, so no real agent server is involved.

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/internal/tunnel"
)

// seenCall is what the loopback target observed for one proxied call.
type seenCall struct {
	method, path, query string
	auth, approval      string
	contentLength       int64
	body                string
}

func captureCall(calls chan<- seenCall, respond http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls <- seenCall{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), approval: r.Header.Get("X-Approval-Token"),
			contentLength: r.ContentLength, body: string(body),
		}
		respond(w, r)
	})
}

func headerValue(headers []tunnel.Header, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) && len(h.Values) > 0 {
			return h.Values[0]
		}
	}
	return ""
}

// TestTunnelGetForwardsMethodPathQueryHeadersAndToken is the ordinary read
// path: the panel's metadata is replayed, the approval header survives, and the
// panel's own Authorization value loses to the local-admin token.
func TestTunnelGetForwardsMethodPathQueryHeadersAndToken(t *testing.T) {
	calls := make(chan seenCall, 1)
	target := captureCall(calls, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	f := newTunnelFixture(t, target, nil)

	headers := []tunnel.Header{
		{Name: "X-Approval-Token", Values: []string{"approval-1"}},
		{Name: "Authorization", Values: []string{"Bearer panel-supplied"}},
	}
	f.openRequest("get-1", http.MethodGet, "/v1/health", "verbose=1", headers)

	meta, body := f.expectFullResponse("get-1")
	if meta.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", meta.Status)
	}
	if got := headerValue(meta.Headers, "ETag"); got != `"v1"` {
		t.Fatalf("ETag = %q, want \"v1\"", got)
	}
	if string(body) != `{"ok":true}` {
		t.Fatalf("body = %q", body)
	}
	call := <-calls
	if call.method != http.MethodGet || call.path != "/v1/health" || call.query != "verbose=1" {
		t.Fatalf("target saw %s %s?%s", call.method, call.path, call.query)
	}
	if call.approval != "approval-1" {
		t.Fatalf("approval header = %q, want approval-1", call.approval)
	}
	if call.auth != "Bearer "+testLocalAdminToken {
		t.Fatalf("Authorization = %q, want the local-admin token", call.auth)
	}
}

// TestTunnelPostStreamsRequestBody sends a body as two BODY frames and checks
// the target received a Content-Length-shaped, byte-identical body.
func TestTunnelPostStreamsRequestBody(t *testing.T) {
	calls := make(chan seenCall, 1)
	target := captureCall(calls, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("echo:" + r.Header.Get("X-Client")))
	})
	f := newTunnelFixture(t, target, nil)

	headers := []tunnel.Header{{Name: "X-Client", Values: []string{"browser"}}}
	f.send(requestFrame(t, "post-1", http.MethodPost, "/v1/files/content", "path=%2Fsrv",
		headers, int64(len("hello world"))))
	f.send(bodyFrame(t, "post-1", tunnel.PhaseRequest, "hello "))
	f.send(bodyFrame(t, "post-1", tunnel.PhaseRequest, "world"))
	f.send(endFrame(t, "post-1", tunnel.PhaseRequest))

	meta, body := f.expectFullResponse("post-1")
	if meta.BodyLen != int64(len("echo:browser")) {
		t.Fatalf("RESPONSE BodyLen = %d, want %d", meta.BodyLen, len("echo:browser"))
	}
	if string(body) != "echo:browser" {
		t.Fatalf("body = %q", body)
	}
	call := <-calls
	if call.method != http.MethodPost || call.path != "/v1/files/content" || call.query != "path=%2Fsrv" {
		t.Fatalf("target saw %s %s?%s", call.method, call.path, call.query)
	}
	if call.body != "hello world" {
		t.Fatalf("target body = %q", call.body)
	}
	if call.contentLength != int64(len("hello world")) {
		t.Fatalf("target ContentLength = %d, want %d", call.contentLength, len("hello world"))
	}
}

// TestTunnelStreamsResponseBeforeHandlerFinishes proves the response is
// forwarded chunk by chunk: the first event arrives while the target is still
// blocked in its handler, which whole-body buffering could not do.
func TestTunnelStreamsResponseBeforeHandlerFinishes(t *testing.T) {
	release := make(chan struct{})
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("target is not a flusher")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("one\n"))
		flusher.Flush()
		<-release
		_, _ = w.Write([]byte("two\n"))
		flusher.Flush()
	})
	f := newTunnelFixture(t, target, nil)

	f.openRequest("sse-1", http.MethodGet, "/v1/logs/tail/stream", "source=site%3Asite.log", nil)
	respFrame := f.expect(tunnel.TypeResponse, 5*time.Second)
	meta, err := respFrame.ParseResponse()
	if err != nil {
		t.Fatalf("parse RESPONSE: %v", err)
	}
	if meta.BodyLen != tunnel.UnknownBodyLen {
		t.Fatalf("streaming RESPONSE BodyLen = %d, want unknown", meta.BodyLen)
	}
	if got := headerValue(meta.Headers, "Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	first := f.expect(tunnel.TypeBody, 5*time.Second)
	if string(first.Payload) != "one\n" {
		t.Fatalf("first chunk = %q, want one", first.Payload)
	}
	close(release)
	second := f.expect(tunnel.TypeBody, 5*time.Second)
	if string(second.Payload) != "two\n" {
		t.Fatalf("second chunk = %q, want two", second.Payload)
	}
	f.expect(tunnel.TypeEnd, 5*time.Second)
}

// TestTunnelCancelStopsLocalRequest: CANCEL ends the loopback call and the
// agent sends no answer of its own, because the peer already finished.
func TestTunnelCancelStopsLocalRequest(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	})
	f := newTunnelFixture(t, target, nil)

	f.openRequest("cancel-1", http.MethodGet, "/v1/logs/tail", "", nil)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("target never saw the request")
	}
	f.send(cancelFrame(t, "cancel-1"))
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("local request was not cancelled")
	}
	if frame, err := f.readFrameErr(250 * time.Millisecond); err == nil {
		t.Fatalf("frame after CANCEL: %+v", frame)
	}
}

// TestTunnelOversizeResponse answers a response above the configured stream
// cap with an ERROR instead of forwarding it.
func TestTunnelOversizeResponse(t *testing.T) {
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 100))
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) { o.MaxStreamBytes = 10 })

	f.openRequest("big-resp", http.MethodGet, "/v1/download", "", nil)
	if meta := f.expectError("big-resp", 5*time.Second); meta.Code != "body_too_large" {
		t.Fatalf("ERROR code = %q, want body_too_large", meta.Code)
	}
}

// TestTunnelOversizeRequestKeepsConnection aborts an over-budget upload with an
// ERROR, then proves the stream that was aborted cannot poison the next one.
func TestTunnelOversizeRequestKeepsConnection(t *testing.T) {
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/slow" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) { o.MaxStreamBytes = 10 })

	f.send(requestFrame(t, "big-req", http.MethodPost, "/v1/slow", "", nil, 20))
	f.send(bodyFrame(t, "big-req", tunnel.PhaseRequest, strings.Repeat("x", 20)))
	if meta := f.expectError("big-req", 5*time.Second); meta.Code != "body_too_large" {
		t.Fatalf("ERROR code = %q, want body_too_large", meta.Code)
	}
	// The panel may have the rest of the aborted body plus its END in flight;
	// those must be discarded rather than closing the tunnel.
	f.send(endFrame(t, "big-req", tunnel.PhaseRequest))
	f.openRequest("after-big", http.MethodGet, "/v1/health", "", nil)
	if _, body := f.expectFullResponse("after-big"); string(body) != "ok" {
		t.Fatalf("body after abort = %q, want ok", body)
	}
}

// TestTunnelStreamLimit opens the cap, rejects the next REQUEST with an ERROR,
// and leaves the first stream running.
func TestTunnelStreamLimit(t *testing.T) {
	started := make(chan struct{}, 2)
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) { o.MaxStreams = 1 })

	f.openRequest("first", http.MethodGet, "/v1/slow", "", nil)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first stream never reached the target")
	}
	f.openRequest("second", http.MethodGet, "/v1/health", "", nil)
	if meta := f.expectError("second", 5*time.Second); meta.Code != "stream_limit" {
		t.Fatalf("ERROR code = %q, want stream_limit", meta.Code)
	}
	f.send(cancelFrame(t, "first"))
}

// TestTunnelIdleTimeout aborts a stream that produces no activity.
func TestTunnelIdleTimeout(t *testing.T) {
	canceled := make(chan struct{})
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(canceled)
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) { o.IdleTimeout = 50 * time.Millisecond })

	f.openRequest("idle-1", http.MethodGet, "/v1/slow", "", nil)
	if meta := f.expectError("idle-1", 5*time.Second); meta.Code != "idle_timeout" {
		t.Fatalf("ERROR code = %q, want idle_timeout", meta.Code)
	}
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("local request was not cancelled by the idle deadline")
	}
}

// TestTunnelTotalTimeout aborts a stream that stays active overall.
func TestTunnelTotalTimeout(t *testing.T) {
	target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	f := newTunnelFixture(t, target, func(o *TunnelOptions) {
		o.IdleTimeout = -1 // disable the idle clock: only the total budget may fire
		o.TotalTimeout = 80 * time.Millisecond
	})

	f.openRequest("total-1", http.MethodGet, "/v1/slow", "", nil)
	if meta := f.expectError("total-1", 5*time.Second); meta.Code != "total_timeout" {
		t.Fatalf("ERROR code = %q, want total_timeout", meta.Code)
	}
}

func bodyFrame(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase, chunk string) tunnel.Frame {
	t.Helper()
	frame, err := tunnel.BodyFrame(id, phase, []byte(chunk))
	if err != nil {
		t.Fatalf("build BODY: %v", err)
	}
	return frame
}

func endFrame(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase) tunnel.Frame {
	t.Helper()
	frame, err := tunnel.EndFrame(id, phase)
	if err != nil {
		t.Fatalf("build END: %v", err)
	}
	return frame
}

func cancelFrame(t *testing.T, id tunnel.StreamID) tunnel.Frame {
	t.Helper()
	frame, err := tunnel.CancelFrame(id)
	if err != nil {
		t.Fatalf("build CANCEL: %v", err)
	}
	return frame
}
