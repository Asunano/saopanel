package client

// F5: the tool call payload shares the stream budget with the text.
//
// The arguments of a tool call are kept until the call runs, and the frames
// that carry them are endless: an upstream that streams arguments forever
// must be cut off like one that streams prose forever.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestToolCallArgumentsAreBounded is F5: exceeding the budget is a classified
// bad_response, not an ever-growing argument string.
func TestToolCallArgumentsAreBounded(t *testing.T) {
	const piece = 128 << 10 // each frame stays well under the 1 MiB line cap
	body := strings.Repeat("x", piece)
	frames := make([]string, 0, 80)
	for i := 0; i < 80; i++ { // 80 * 128 KiB = 10 MiB, above the limit
		frames = append(frames, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a",`+
			`"function":{"name":"read_file","arguments":"`+body+`"}}]}}]}`)
	}
	srv := newSSE(t, frames...)

	_, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeBadResponse {
		t.Fatalf("err = %v, want %s", err, CodeBadResponse)
	}
}

// TestToolCallArgumentsUnderTheBudgetStillParse is the other half: a call that
// stays inside the budget is still assembled.
func TestToolCallArgumentsUnderTheBudgetStillParse(t *testing.T) {
	const piece = 128 << 10
	body := strings.Repeat("x", piece)
	frames := make([]string, 0, 9) // 1 MiB of arguments, well inside the limit
	for i := 0; i < 8; i++ {
		frames = append(frames, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a",`+
			`"function":{"name":"read_file","arguments":"`+body+`"}}]}}]}`)
	}
	frames = append(frames, `[DONE]`)
	srv := newSSE(t, frames...)

	res, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 1 || len(res.ToolCalls[0].Args) != 8*piece {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
}
