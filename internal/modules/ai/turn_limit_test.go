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

// TestHTTPSessionBudgetExhaustedIsCoded: the per-conversation budget is a
// terminal, coded stop, not a silent cap. The operator sees the stable code and
// the two ways forward; the turn still ends with a done frame.
func TestHTTPSessionBudgetExhaustedIsCoded(t *testing.T) {
	h := newHarness(t, newModel(t, multiRead("call_", 2)), func(l *loop.Limits) {
		l.PerSession = 1
	})
	evs, _ := chatEvents(t, h, "", "two reads")
	e := find(t, evs, "error")
	if !strings.Contains(e.Data, "session_budget_exhausted") {
		t.Fatalf("error = %s", e.Data)
	}
	if !strings.Contains(e.Data, "request_more_calls") || !strings.Contains(e.Data, "新建对话") {
		t.Fatalf("advice is missing from the error: %s", e.Data)
	}
	var done struct {
		FinishReason string `json:"finish_reason"`
	}
	decodeInto(t, find(t, evs, "done"), &done)
	if done.FinishReason != "error" {
		t.Fatalf("done = %+v", done)
	}
	// The refusal is in the model's history too, not only on the wire: the
	// provider must be able to read why the call did not run.
	sess, ok := h.store.Get(doneSession(t, evs))
	if !ok {
		t.Fatal("session is gone")
	}
	last := sess.Messages[len(sess.Messages)-1]
	if last.Role != "tool" || !strings.Contains(last.Content, "session_budget_exhausted") {
		t.Fatalf("last message = %+v", last)
	}
}
