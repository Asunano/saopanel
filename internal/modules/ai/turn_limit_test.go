package ai

// The per-turn call guard: four reads fit inside the default budget, and the
// call that does not fit is refused before it is announced — with one coded
// result per announced call, so the assistant message never keeps an orphan.

import (
	"strings"
	"testing"

	"saopanel/internal/ai/loop"
)

func TestHTTPFourReadsWithinDefaultTurnLimit(t *testing.T) {
	h := newHarness(t, newModel(t, multiRead("call_", 4), text("done")), nil)
	evs, _ := chatEvents(t, h, "", "four reads")
	if n := eventCount(evs, "error"); n != 0 {
		t.Fatalf("four reads produced %d errors: %s", n, h.logs.String())
	}
	if n := eventCount(evs, "tool_result"); n != 4 {
		t.Fatalf("tool results = %d, want 4", n)
	}
	if find(t, evs, "done").Data == "" {
		t.Fatal("no done frame")
	}
}

func TestHTTPFourCallsOverTurnLimitIsTerminal(t *testing.T) {
	h := newHarness(t, newModel(t, multiRead("call_", 4)), func(l *loop.Limits) {
		// Pin the guard to three calls: the default is looser, but the over-limit
		// path must still terminate cleanly and leave one result per call.
		l.PerTurn = 3
	})
	evs, _ := chatEvents(t, h, "", "four reads")
	if e := find(t, evs, "error"); !strings.Contains(e.Data, "single_turn_tool_limit") {
		t.Fatalf("error = %s", e.Data)
	}
	if find(t, evs, "done").Data == "" {
		t.Fatal("no done frame")
	}
	// The fourth call is refused before it is announced, so the session must
	// still carry one tool result for each of the four assistant tool_calls.
	sess, ok := h.store.Get(doneSession(t, evs))
	if !ok {
		t.Fatal("session is gone")
	}
	var ids []string
	for _, m := range sess.Messages {
		if m.Role == "tool" {
			ids = append(ids, m.ToolCallID)
		}
	}
	if strings.Join(ids, ",") != "call_0,call_1,call_2,call_3" {
		t.Fatalf("tool result ids = %v\n%s", ids, h.logs.String())
	}
	if !strings.Contains(sess.Messages[len(sess.Messages)-1].Content, "single_turn_tool_limit") {
		t.Fatalf("fourth result is not a coded error: %s", sess.Messages[len(sess.Messages)-1].Content)
	}
}
