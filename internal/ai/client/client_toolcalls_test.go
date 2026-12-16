package client

// Tool-call assembly and the stream budget: the two places where a gateway
// that does not speak the format exactly as OpenAI documents it used to make
// the panel lose a tool call, mangle a name, or grow without bound.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestSparseToolCallIndexesAreKept: a lost frame upstream (or a gateway that
// renumbers) leaves a gap in the index range. Iterating 0..len-1 used to drop
// every call after the gap, so the panel silently executed one of two.
func TestSparseToolCallIndexesAreKept(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"read_file","arguments":"{\"path\":\"/a\"}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":2,"id":"call_b","function":{"name":"list_dir","arguments":"{\"path\":\"/b\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	)
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v, want 2 (index 0 and 2)", res.ToolCalls)
	}
	// Sorted by index: the call that started first is first.
	if res.ToolCalls[0].ID != "call_a" || res.ToolCalls[1].ID != "call_b" {
		t.Fatalf("order = %s, %s", res.ToolCalls[0].ID, res.ToolCalls[1].ID)
	}
	if res.ToolCalls[0].Name != "read_file" || res.ToolCalls[1].Name != "list_dir" {
		t.Fatalf("names = %q, %q", res.ToolCalls[0].Name, res.ToolCalls[1].Name)
	}
}

// TestToolCallsWithoutIndexStaySeparate: gateways that omit `index` used to
// collapse every call of the turn into slot 0, which produced the impossible
// tool name "read_filelist_dir" and a JSON body no parser accepts.
func TestToolCallsWithoutIndexStaySeparate(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`,
		// A continuation fragment carries neither index nor id: it belongs to
		// the call that is already open.
		`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"th\":\"/var/www/x\"}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_b","function":{"name":"list_dir","arguments":"{\"path\":\"/tmp\"}"}}]}}]}`,
		`[DONE]`,
	)
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v, want 2", res.ToolCalls)
	}
	first, second := res.ToolCalls[0], res.ToolCalls[1]
	if first.ID != "call_a" || first.Name != "read_file" || string(first.Args) != `{"path":"/var/www/x"}` {
		t.Fatalf("first call = %+v (%s)", first, first.Args)
	}
	if second.ID != "call_b" || second.Name != "list_dir" || string(second.Args) != `{"path":"/tmp"}` {
		t.Fatalf("second call = %+v (%s)", second, second.Args)
	}
}

// TestToolCallReusingOneIndex: some proxies send two calls under index 0. A
// different id on an occupied slot is a new call, not more of the old one.
func TestToolCallReusingOneIndex(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"read_file","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_b","function":{"name":"list_dir","arguments":"{}"}}]}}]}`,
		`[DONE]`,
	)
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v, want 2", res.ToolCalls)
	}
	if res.ToolCalls[0].ID != "call_a" || res.ToolCalls[0].Name != "read_file" {
		t.Fatalf("first call = %+v", res.ToolCalls[0])
	}
	if res.ToolCalls[1].ID != "call_b" || res.ToolCalls[1].Name != "list_dir" {
		t.Fatalf("second call = %+v", res.ToolCalls[1])
	}
}

// TestToolNameIsNotDoubled: a gateway may resend the whole function name on
// every frame instead of sending it in pieces. Appending blindly doubles it.
func TestToolNameIsNotDoubled(t *testing.T) {
	srv := newSSE(t,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"read_file","arguments":"th\":\"/x\"}"}}]}}]}`,
		`[DONE]`,
	)
	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v, want 1", res.ToolCalls)
	}
	if got := res.ToolCalls[0].Name; got != "read_file" {
		t.Fatalf("name = %q, want read_file", got)
	}
	if got := string(res.ToolCalls[0].Args); got != `{"path":"/x"}` {
		t.Fatalf("args = %s", got)
	}
}

func TestAppendName(t *testing.T) {
	cases := []struct{ have, fragment, want string }{
		{"", "read_file", "read_file"},
		{"read_", "file", "read_file"},
		{"read_file", "", "read_file"},
		{"read_file", "read_file", "read_file"},
		{"read_file", "read_file_v2", "read_file_v2"},
		{"read_", "read_file", "read_file"},
	}
	for _, tc := range cases {
		if got := appendName(tc.have, tc.fragment); got != tc.want {
			t.Fatalf("appendName(%q, %q) = %q, want %q", tc.have, tc.fragment, got, tc.want)
		}
	}
}

// TestStreamContentIsBounded is the "an abnormal upstream must not take the
// panel down with it" case: content and reasoning share one 8 MiB budget, and
// exceeding it is a classified bad_response, not an ever-growing string.
func TestStreamContentIsBounded(t *testing.T) {
	const piece = 128 << 10 // each frame stays well under the 1 MiB line cap
	body := strings.Repeat("x", piece)
	frames := make([]string, 0, 48)
	for i := 0; i < 48; i++ { // 48 * 2 * 128 KiB = 12 MiB, above the limit
		frames = append(frames, `{"choices":[{"delta":{"content":"`+body+
			`","reasoning_content":"`+body+`"}}]}`)
	}
	srv := newSSE(t, frames...)

	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeBadResponse {
		t.Fatalf("err = %v, want %s", err, CodeBadResponse)
	}
	if kept := len(res.Content) + len(res.Reasoning); kept > maxStreamBytes {
		t.Fatalf("kept %d bytes, want <= %d", kept, maxStreamBytes)
	}
	if res.Deltas == 0 {
		t.Fatal("the deltas before the limit were not counted")
	}
}
