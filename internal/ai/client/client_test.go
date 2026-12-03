package client

import (
	"context"
	"encoding/json"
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

// TestReasoningIsSeparatedFromTheAnswer: DeepSeek streams reasoning_content
// before content; the two must not be concatenated, and the reasoning count as
// a visible delta so a retry cannot replay it silently.
func TestReasoningIsSeparatedFromTheAnswer(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"reasoning_content":"先看"}}]}`,
		`{"choices":[{"delta":{"reasoning_content":"日志"}}]}`,
		`{"choices":[{"delta":{"content":"结论"}}]}`,
		`[DONE]`,
	)
	var reasoning, answer strings.Builder
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{
		OnReasoning: func(s string) { reasoning.WriteString(s) },
		OnDelta:     func(s string) { answer.WriteString(s) },
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if reasoning.String() != "先看日志" || res.Reasoning != "先看日志" {
		t.Fatalf("reasoning = %q / %q", reasoning.String(), res.Reasoning)
	}
	if answer.String() != "结论" || res.Content != "结论" {
		t.Fatalf("answer = %q / %q", answer.String(), res.Content)
	}
	if res.Deltas != 3 {
		t.Fatalf("visible deltas = %d, want 3 (2 reasoning + 1 answer)", res.Deltas)
	}
}

// TestReasoningFieldSpelling: some gateways spell the field "reasoning".
func TestReasoningFieldSpelling(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"reasoning":"想一下"}}]}`,
		`{"choices":[{"delta":{"content":"好"}}]}`,
		`[DONE]`,
	)
	var got strings.Builder
	if _, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{
		OnReasoning: func(s string) { got.WriteString(s) },
	}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if got.String() != "想一下" {
		t.Fatalf("reasoning = %q", got.String())
	}
}

// TestAssistantMessageEchoesReasoning: DeepSeek rejects a follow-up tool request
// whose assistant message dropped thinking, so the field must reach the wire.
func TestAssistantMessageEchoesReasoning(t *testing.T) {
	raw, err := json.Marshal(Message{
		Role: "assistant", Content: "", ReasoningContent: "thinking",
		ToolCalls: []MessageToolCall{{ID: "c1", Type: "function"}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"reasoning_content":"thinking"`) {
		t.Fatalf("body = %s", raw)
	}
	empty, err := json.Marshal(Message{Role: "assistant", Content: "x"})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if strings.Contains(string(empty), "reasoning_content") {
		t.Fatalf("empty reasoning should be omitted: %s", empty)
	}
}
