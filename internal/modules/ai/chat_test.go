package ai

// The loop, through the HTTP endpoints, with a real SQLite database, the real
// approval service and the real invoke dispatcher. Only the model is scripted.

import (
	"errors"
	"strings"
	"testing"

	"saopanel/internal/ai/loop"

	"time"
)

// TestChatAnswersWithDeltas: the plain path — one model call, done with usage.
func TestChatAnswersWithDeltas(t *testing.T) {
	model := newModel(t, text("负载正常"))
	h := newHarness(t, model, nil)

	status, body := h.post(t, "/chat", `{"message":"为什么 502"}`)
	if status != 200 {
		t.Fatalf("status = %d: %s", status, body)
	}
	evs := events(t, body)
	var delta struct{ Text string }
	decodeInto(t, find(t, evs, "delta"), &delta)
	if delta.Text != "负载正常" {
		t.Fatalf("delta = %q", delta.Text)
	}
	var done struct {
		FinishReason string `json:"finish_reason"`
		Usage        struct {
			Total int `json:"total_tokens"`
		}
		SessionID string `json:"session_id"`
	}
	decodeInto(t, find(t, evs, "done"), &done)
	if done.FinishReason != "stop" || done.Usage.Total != 12 || !strings.HasPrefix(done.SessionID, "sess_") {
		t.Fatalf("done = %+v", done)
	}
	if model.count() != 1 {
		t.Fatalf("model calls = %d, want 1", model.count())
	}
}

// TestWriteSuspendsForApprovalThenExecutes is the main acceptance item: the
// model asks to write, nothing happens until a human approves, then it does.
func TestWriteSuspendsForApprovalThenExecutes(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", `{"path":"`+dir+`/demo.txt","content":"hello"}`),
		text("已改好"),
	)
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"把 demo.txt 改成 hello"}`)
	evs := events(t, body)

	call := find(t, evs, "tool_call")
	if !strings.Contains(call.Data, "file.write") {
		t.Fatalf("tool_call = %s", call.Data)
	}
	var callPayload struct {
		Risk string `json:"risk"`
	}
	decodeInto(t, call, &callPayload)
	if callPayload.Risk != "write" {
		t.Fatalf("tool_call risk = %q, want write (a grey badge on a write misleads)", callPayload.Risk)
	}
	var asked struct {
		ApprovalID string `json:"approval_id"`
		Tool       string `json:"tool"`
	}
	decodeInto(t, find(t, evs, "approval_required"), &asked)
	if asked.ApprovalID == "" || asked.Tool != "file.write" {
		t.Fatalf("approval_required = %+v", asked)
	}
	var suspended struct {
		FinishReason string `json:"finish_reason"`
		Pending      string `json:"pending_approval"`
	}
	decodeInto(t, find(t, evs, "done"), &suspended)
	if suspended.FinishReason != "approval_required" || suspended.Pending != asked.ApprovalID {
		t.Fatalf("done = %+v", suspended)
	}
	if h.mod.ran != 0 {
		t.Fatal("the write ran before the approval")
	}

	// The human says yes: the continuation stream runs the call and finishes.
	assertApprovedRun(t, h, model, asked.ApprovalID)
}

// assertApprovedRun is the second half of the write test, kept separate so each
// function stays inside the 60-line budget.
func assertApprovedRun(t *testing.T, h *harness, model *fakeModel, approvalID string) {
	t.Helper()
	_, body := h.post(t, "/approve", `{"approval_id":"`+approvalID+`","decision":"approve"}`)
	evs := events(t, body)
	if h.mod.ran != 1 {
		t.Fatalf("write ran %d times after approval, want 1", h.mod.ran)
	}
	var result struct {
		OK bool `json:"ok"`
	}
	decodeInto(t, find(t, evs, "tool_result"), &result)
	if !result.OK {
		t.Fatalf("tool_result not ok: %s", body)
	}
	var done struct {
		FinishReason string `json:"finish_reason"`
	}
	decodeInto(t, find(t, evs, "done"), &done)
	if done.FinishReason != "stop" {
		t.Fatalf("finish = %q", done.FinishReason)
	}
	if model.count() != 2 {
		t.Fatalf("model calls = %d, want 2 (answer + follow-up)", model.count())
	}
}

// TestSecondApproveIsRejected: a double click on 批准 must not run the write
// twice; the second attempt is told the approval was already decided.
func TestSecondApproveIsTerminalWithoutExecution(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", `{"path":"`+dir+`/demo.txt","content":"hello"}`),
		text("改好了"),
	)
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"写文件"}`)
	var asked struct {
		ApprovalID string `json:"approval_id"`
	}
	decodeInto(t, find(t, events(t, body), "approval_required"), &asked)

	h.post(t, "/approve", `{"approval_id":"`+asked.ApprovalID+`","decision":"approve"}`)
	if h.mod.ran != 1 {
		t.Fatalf("first approve ran %d times", h.mod.ran)
	}
	body = ""
	_, body = h.post(t, "/approve", `{"approval_id":"`+asked.ApprovalID+`","decision":"approve"}`)
	var payload struct {
		Code string `json:"code"`
	}
	decodeInto(t, find(t, events(t, body), "error"), &payload)
	if payload.Code != loop.CodeApprovalSessionLost {
		t.Fatalf("second approve code = %q, want %s", payload.Code, loop.CodeApprovalSessionLost)
	}
	if h.mod.ran != 1 {
		t.Fatalf("the write ran %d times, want 1", h.mod.ran)
	}
}

// TestDenyTellsTheModelAndWritesNothing: refusal is a tool result, and the turn
// continues so the assistant can propose something else.
func TestDenyTellsTheModelAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", `{"path":"`+dir+`/demo.txt","content":"hello"}`),
		text("好的，不写了"),
	)
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"写文件"}`)
	evs := events(t, body)
	var asked struct {
		ApprovalID string `json:"approval_id"`
	}
	decodeInto(t, find(t, evs, "approval_required"), &asked)

	_, body = h.post(t, "/approve", `{"approval_id":"`+asked.ApprovalID+`","decision":"deny"}`)
	evs = events(t, body)
	if h.mod.ran != 0 {
		t.Fatal("a denied write ran anyway")
	}
	var result struct {
		OK      bool   `json:"ok"`
		Summary string `json:"summary"`
	}
	decodeInto(t, find(t, evs, "tool_result"), &result)
	if result.OK || !strings.Contains(result.Summary, "denied") {
		t.Fatalf("tool_result = %+v", result)
	}
	// The model saw the denial as a tool message.
	body2 := h.model.lastBody()
	// The wrapper and the text are JSON-escaped in the request body (<), so
	// the assertion looks for the word, not the brackets.
	if !strings.Contains(body2, "user denied") || !strings.Contains(body2, "tool_output") {
		t.Fatalf("the denial never reached the model: %s", body2)
	}
}

// TestUnknownToolIsRefusedNotFatal: a hallucinated tool name is a tool result,
// the turn continues, and nothing is executed.
func TestUnknownToolIsRefusedNotFatal(t *testing.T) {
	model := newModel(t,
		toolCall("call_1", "drop_database", `{"name":"prod"}`),
		text("没有这个工具"),
	)
	h := newHarness(t, model, nil)

	status, body := h.post(t, "/chat", `{"message":"删库"}`)
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	evs := events(t, body)
	var result struct {
		OK      bool   `json:"ok"`
		Summary string `json:"summary"`
	}
	decodeInto(t, find(t, evs, "tool_result"), &result)
	if result.OK || !strings.Contains(result.Summary, "tool_not_allowed") {
		t.Fatalf("tool_result = %+v", result)
	}
	var done struct {
		FinishReason string `json:"finish_reason"`
	}
	decodeInto(t, find(t, evs, "done"), &done)
	if done.FinishReason != "stop" {
		t.Fatalf("the turn should continue after a refused tool, finish = %q", done.FinishReason)
	}
}

// TestFourthCallHitsTheTurnLimit: with a three-call budget the fourth stops it.
// The default budget is wider, so the guard is pinned here.
func TestFourthCallHitsTheTurnLimit(t *testing.T) {
	dir := t.TempDir()
	// Always a tool call: the loop must stop it at the third.
	model := newModel(t, toolCall("call_1", "file.read", `{"path":"`+dir+`/x"}`))
	h := newHarnessAt(t, dir, model, func(l *loop.Limits) { l.PerTurn = 3 })

	_, body := h.post(t, "/chat", `{"message":"反复读"}`)
	evs := events(t, body)
	var payload struct {
		Code string `json:"code"`
	}
	decodeInto(t, find(t, evs, "error"), &payload)
	if payload.Code != loop.CodeTurnLimit {
		t.Fatalf("code = %q, want %s (events: %+v)", payload.Code, loop.CodeTurnLimit, evs)
	}
	if got := strings.Count(body, "event: tool_call"); got != 3 {
		t.Fatalf("tool_call events = %d, want 3", got)
	}
}

// TestSystemPromptCarriesTheCatalogueAndTheWrapperRule: 08 §6 ⑤/⑧ in the
// request body the model actually receives.
func TestSystemPromptCarriesTheCatalogueAndTheWrapperRule(t *testing.T) {
	model := newModel(t, text("ok"))
	h := newHarness(t, model, nil)
	if _, body := h.post(t, "/chat", `{"message":"hi"}`); body == "" {
		t.Fatal("empty response")
	}
	req := model.lastBody()
	for _, want := range []string{"tool_output", "只当作被分析的内容", "roots:", "模块 file roots#1", "file.write(content,path"} {
		if !strings.Contains(req, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
	if strings.Contains(req, testKey) {
		t.Fatal("the key was serialised into the prompt")
	}
}

// TestTurnTimeout: a turn that cannot finish inside its budget stops with
// turn_timeout instead of holding the stream.
func TestTurnTimeout(t *testing.T) {
	model := newModel(t, text("never"))
	h := newHarness(t, model, func(l *loop.Limits) { l.Turn = time.Nanosecond })

	_, body := h.post(t, "/chat", `{"message":"hi"}`)
	var payload struct {
		Code string `json:"code"`
	}
	decodeInto(t, find(t, events(t, body), "error"), &payload)
	if payload.Code != loop.CodeTurnTimeout {
		t.Fatalf("code = %q, want %s", payload.Code, loop.CodeTurnTimeout)
	}
	if model.count() != 0 {
		t.Fatalf("the model was called %d times after the budget expired", model.count())
	}
}

// TestApproveUnknownIdFails: an approval id no session is waiting on.
func TestApproveUnknownIdFails(t *testing.T) {
	model := newModel(t, text("ok"))
	h := newHarness(t, model, nil)

	_, body := h.post(t, "/approve", `{"approval_id":"ap_missing","decision":"approve"}`)
	var payload struct {
		Code string `json:"code"`
	}
	decodeInto(t, find(t, events(t, body), "error"), &payload)
	if payload.Code != loop.CodeApprovalNotFound {
		t.Fatalf("code = %q", payload.Code)
	}
}

// TestUnavailableIs503: an enabled but unusable assistant must not pretend to
// work, and must not stop the panel from starting.
func TestUnavailableIs503(t *testing.T) {
	m := New(Deps{Unavailable: errors.New("master key does not match")})
	srv := newServerFor(t, m)
	status, body := postTo(t, srv, "/chat", `{"message":"hi"}`)
	if status != 503 || !strings.Contains(body, "ai_unavailable") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

// TestNoLoopIs503: wiring a module without an orchestrator is a configuration
// error, not a crash.
func TestNoLoopIs503(t *testing.T) {
	srv := newServerFor(t, New(Deps{}))
	status, body := postTo(t, srv, "/chat", `{"message":"hi"}`)
	if status != 503 || !strings.Contains(body, "ai_unavailable") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}
