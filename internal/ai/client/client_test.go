package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// sseServer serves one scripted stream and records the request body.
type sseServer struct {
	*httptest.Server
	mu   sync.Mutex
	body string
}

func newSSE(t *testing.T, frames ...string) *sseServer {
	t.Helper()
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.body = readAll(r)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, f := range frames {
			fmt.Fprintf(w, "data: %s\n\n", f)
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func readAll(r *http.Request) string {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			return b.String()
		}
	}
}

func testReq(base string) Request {
	return Request{BaseURL: base, Model: "test-model", APIKey: "sk-test",
		Messages: []Message{{Role: "user", Content: "hi"}}}
}

// TestStreamDeltasAndUsage: the happy path a curl -N shows.
func TestStreamDeltasAndUsage(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"content":"你"}}]}`,
		`{"choices":[{"delta":{"content":"好"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
		`[DONE]`,
	)
	var got strings.Builder
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{
		OnDelta: func(s string) { got.WriteString(s) },
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if got.String() != "你好" {
		t.Fatalf("deltas = %q", got.String())
	}
	if res.Deltas != 2 {
		t.Fatalf("deltas counted = %d", res.Deltas)
	}
	if res.Usage.Total != 7 || res.Usage.Prompt != 5 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if res.FinishReason != "stop" {
		t.Fatalf("finish = %q", res.FinishReason)
	}
	// The request asked for a stream and for usage; without those the parser
	// above would have nothing to read.
	if !strings.Contains(srv.body, `"stream":true`) || !strings.Contains(srv.body, "include_usage") {
		t.Fatalf("request body = %s", srv.body)
	}
	if !strings.Contains(srv.body, `"model":"test-model"`) {
		t.Fatalf("model missing from body: %s", srv.body)
	}
}

// TestToolCallIsAssembledFromFragments: OpenAI sends name and arguments in
// pieces; a partial argument list is not callable, so they are joined.
func TestToolCallIsAssembledFromFragments(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"file.read","arguments":"{\"pa"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"/var/www/x\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	)
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	tc := res.ToolCalls[0]
	if tc.ID != "call_1" || tc.Name != "file.read" || string(tc.Args) != `{"path":"/var/www/x"}` {
		t.Fatalf("assembled call = %+v (%s)", tc, tc.Args)
	}
	if res.FinishReason != "tool_calls" {
		t.Fatalf("finish = %q", res.FinishReason)
	}
}

// TestStatusClassification covers the acceptance table: 401 no retry, 429 with
// retry_after, 5xx treated as unreachable (retry once).
func TestStatusClassification(t *testing.T) {
	cases := []struct {
		status     int
		header     string
		wantCode   string
		wantRetry  bool
		wantAfter  time.Duration
		stopBefore bool
	}{
		{status: 401, wantCode: CodeUnauthorized},
		{status: 403, wantCode: CodeUnauthorized},
		{status: 429, header: "3", wantCode: CodeRateLimited, wantAfter: 3 * time.Second},
		{status: 500, wantCode: CodeUnreachable, wantRetry: true},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.header != "" {
				w.Header().Set("Retry-After", tc.header)
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, `{"error":{"message":"nope"}}`)
		}))
		_, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
		srv.Close()

		var ce *Error
		if !errors.As(err, &ce) {
			t.Fatalf("status %d: err = %v, want a classified Error", tc.status, err)
		}
		if ce.Code != tc.wantCode || ce.Retryable != tc.wantRetry {
			t.Fatalf("status %d: %+v", tc.status, ce)
		}
		if ce.RetryAfter != tc.wantAfter {
			t.Fatalf("status %d: retry_after = %v, want %v", tc.status, ce.RetryAfter, tc.wantAfter)
		}
	}
}

// TestUnreachableIsRetryable: a closed port is the "provider_unreachable" case.
func TestUnreachableIsRetryable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listening now

	_, err = New().Stream(context.Background(), testReq("http://"+addr), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeUnreachable || !ce.Retryable {
		t.Fatalf("err = %v, want provider_unreachable/retryable", err)
	}
}

// TestTimeoutIsClassifiedAndRetryable: a server that never answers.
func TestTimeoutIsClassifiedAndRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Keep writing so the server notices the client going away; a handler
		// that only sleeps hides the disconnect and makes Close() hang.
		deadline := time.After(3 * time.Second)
		for {
			select {
			case <-r.Context().Done():
				return
			case <-deadline:
				return
			default:
			}
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := New().Stream(ctx, testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeTimeout || !ce.Retryable {
		t.Fatalf("err = %v, want provider_timeout/retryable", err)
	}
}

// TestCancelStopsTheUpstream is the Ctrl-C acceptance item: the request context
// reaches net/http, the handler sees its context die, and the call returns
// immediately instead of waiting for the 60s client timeout.
func TestCancelStopsTheUpstream(t *testing.T) {
	upstreamDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		// A write is how a server learns the client is gone: the first failed
		// flush after the cancel is the proof the upstream request died.
		deadline := time.After(5 * time.Second)
		for {
			select {
			case <-r.Context().Done():
				close(upstreamDone)
				return
			case <-deadline:
				return
			default:
			}
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				close(upstreamDone)
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := New().Stream(ctx, testReq(srv.URL), Callbacks{})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Stream took %v after cancel, want < 1s", elapsed)
	}
	if !errors.Is(err, context.Canceled) && err == nil {
		t.Fatalf("err = %v, want the cancellation to surface", err)
	}
	select {
	case <-upstreamDone:
	case <-time.After(time.Second):
		t.Fatal("upstream request was not cancelled within 1s")
	}
}

// TestNoKeyMeansNoAuthorizationHeader: ollama takes none, and sending an empty
// bearer token upsets some gateways.
func TestNoKeyMeansNoAuthorizationHeader(t *testing.T) {
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	req := testReq(srv.URL)
	req.APIKey = ""
	if _, err := New().Stream(context.Background(), req, Callbacks{}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if seen != "" {
		t.Fatalf("Authorization = %q, want none", seen)
	}
}

// TestBadFrameIsReported: a proxy that injects HTML must not parse as silence.
func TestBadFrameIsReported(t *testing.T) {
	srv := newSSE(t, `<html>gateway</html>`)
	_, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeBadResponse {
		t.Fatalf("err = %v, want provider_bad_response", err)
	}
}
