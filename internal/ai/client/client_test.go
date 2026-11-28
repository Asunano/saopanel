package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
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

// TestModelControlsAreOptional: auto/empty adds nothing, while an explicit
// thinking switch, effort and output cap travel in the OpenAI-compatible body.
func TestModelControlsAreOptional(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	)
	req := testReq(srv.URL)
	_, err := New().Stream(context.Background(), req, Callbacks{})
	if err != nil {
		t.Fatalf("Stream default: %v", err)
	}
	for _, unwanted := range []string{"thinking", "reasoning_effort", "max_tokens"} {
		if strings.Contains(srv.body, unwanted) {
			t.Fatalf("default request unexpectedly has %q: %s", unwanted, srv.body)
		}
	}

	srv2 := newSSE(t,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	)
	req2 := testReq(srv2.URL)
	req2.Thinking, req2.ReasoningEffort, req2.MaxTokens = "on", "xhigh", 8192
	if _, err := New().Stream(context.Background(), req2, Callbacks{}); err != nil {
		t.Fatalf("Stream controls: %v", err)
	}
	for _, wanted := range []string{
		`"thinking":{"type":"enabled"}`,
		`"reasoning_effort":"xhigh"`,
		`"max_tokens":8192`,
	} {
		if !strings.Contains(srv2.body, wanted) {
			t.Fatalf("request body missing %s: %s", wanted, srv2.body)
		}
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
