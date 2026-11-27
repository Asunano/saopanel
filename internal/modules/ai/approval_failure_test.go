package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
)

type approvalOverride struct {
	loop.Approvals
	failApprove      bool
	consumeBeforeErr bool
	getStatus        approval.Status
	failCreateAt     int
	creates          int
}

func (a *approvalOverride) Create(ctx context.Context, req approval.Request) (approval.Approval, error) {
	a.creates++
	if a.creates == a.failCreateAt {
		return approval.Approval{}, errors.New("approval store unavailable")
	}
	return a.Approvals.Create(ctx, req)
}

func (a *approvalOverride) Approve(ctx context.Context, id, by string) (approval.Approval, error) {
	if a.consumeBeforeErr {
		// The store recorded the decision but the reply was lost. Resume must
		// query the row instead of assuming the decision never landed.
		if _, err := a.Approvals.Approve(ctx, id, by); err != nil {
			return approval.Approval{}, err
		}
		return approval.Approval{}, errors.New("approval reply lost")
	}
	if a.failApprove {
		return approval.Approval{}, errors.New("approval store unavailable")
	}
	return a.Approvals.Approve(ctx, id, by)
}

func (a *approvalOverride) Get(ctx context.Context, id string) (approval.Approval, error) {
	if a.getStatus != "" {
		return approval.Approval{ID: id, Status: a.getStatus}, nil
	}
	return a.Approvals.Get(ctx, id)
}

func eventData(t *testing.T, e event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Data), &m); err != nil {
		t.Fatalf("decode %s: %v (%s)", e.Name, err, e.Data)
	}
	return m
}

func chatEvents(t *testing.T, h *harness, session, message string) ([]event, string) {
	t.Helper()
	body := `{"message":` + quote(message) + ``
	if session != "" {
		body += `,"session_id":` + quote(session)
	}
	body += `}`
	status, raw := postTo(t, h.srv, "/chat", body)
	if status != 200 {
		t.Fatalf("chat status = %d body = %s", status, raw)
	}
	return events(t, raw), session
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func eventCount(evs []event, name string) int {
	n := 0
	for _, e := range evs {
		if e.Name == name {
			n++
		}
	}
	return n
}

func doneSession(t *testing.T, evs []event) string {
	t.Helper()
	d := find(t, evs, "done")
	var m map[string]any
	_ = json.Unmarshal([]byte(d.Data), &m)
	sid, _ := m["session_id"].(string)
	return sid
}

func approvalID(t *testing.T, evs []event) string {
	t.Helper()
	a := find(t, evs, "approval_required")
	var m map[string]any
	_ = json.Unmarshal([]byte(a.Data), &m)
	id, _ := m["approval_id"].(string)
	if id == "" {
		t.Fatalf("no approval id: %s", a.Data)
	}
	return id
}

func terminal(t *testing.T, raw string) (event, event) {
	t.Helper()
	evs := events(t, raw)
	counts := map[string]int{}
	for _, e := range evs {
		counts[e.Name]++
	}
	if counts["error"] != 1 || counts["done"] != 1 {
		t.Fatalf("terminal frames = %+v body=%s", counts, raw)
	}
	return find(t, evs, "error"), find(t, evs, "done")
}

func multiRead(idPrefix string, n int) string {
	return multiToolCall("file.read", `{"path":"x"}`, idPrefix, n)
}

// multiToolCall scripts one assistant response with n calls of the same tool.
func multiToolCall(name, args, idPrefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `data: {"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"%s%d",`+
			`"function":{"name":%q,"arguments":%q}}]}}]}`+"\n\n", i, idPrefix, i, name, args)
	}
	b.WriteString(`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n")
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func TestHTTPApprovalStoreFailureKeepsPendingAndRetries(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"x"}`, dir+"/a.txt")), text("written"))
	ov := &approvalOverride{failApprove: true}
	h := newHarnessFull(t, dir, model, nil, func(a loop.Approvals) loop.Approvals {
		ov.Approvals = a
		return ov
	})
	evs, _ := chatEvents(t, h, "", "write once")
	id := approvalID(t, evs)

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	ep, dp := terminal(t, raw)
	em := eventData(t, ep)
	if em["code"] != "approval_decision_failed" || em["pending_approval"] != id {
		t.Fatalf("error payload = %s", ep.Data)
	}
	dm := eventData(t, dp)
	if dm["pending_approval"] != id {
		t.Fatalf("done payload = %s", dp.Data)
	}

	ov.failApprove = false
	status, raw = postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("retry status = %d body = %s", status, raw)
	}
	if len(events(t, raw)) < 2 || find(t, events(t, raw), "done").Data == "" {
		t.Fatalf("retry did not finish: %s", raw)
	}
	if model.count() != 2 {
		t.Fatalf("model hits = %d, retry did not run the turn", model.count())
	}

	// The nonce is now used and the batch is gone. A third approval must not
	// claim the tool executed; it reports the lost session instead.
	status, raw = postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("third status = %d body = %s", status, raw)
	}
	ep, _ = terminal(t, raw)
	em = eventData(t, ep)
	if em["code"] != "approval_session_lost" || em["approval_committed"] != nil || em["decision"] != nil {
		t.Fatalf("used-without-session payload = %s", ep.Data)
	}
}

func TestHTTPApprovalReplyLostAfterConsumeKeepsCommit(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"x"}`, dir+"/lost.txt")), text("written"))
	ov := &approvalOverride{consumeBeforeErr: true}
	h := newHarnessFull(t, dir, model, nil, func(a loop.Approvals) loop.Approvals {
		ov.Approvals = a
		return ov
	})
	evs, _ := chatEvents(t, h, "", "lost reply")
	id := approvalID(t, evs)

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["code"] != "approval_already_decided" || em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("consumed-but-lost payload = %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("consumed decision still carries pending: %s", ep.Data)
	}
	if n := eventCount(events(t, raw), "tool_result"); n != 1 {
		t.Fatalf("tool results = %d, want the approved write once: %s", n, raw)
	}
	if h.mod.ran != 1 {
		t.Fatalf("write ran %d times, want 1", h.mod.ran)
	}
}

func TestHTTPApprovalExpiredIsTerminal(t *testing.T) {
	dir := t.TempDir()
	ov := &approvalOverride{}
	h := newHarnessFull(t, dir, newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"x"}`, dir+"/expired.txt"))), nil,
		func(a loop.Approvals) loop.Approvals {
			ov.Approvals = a
			return ov
		})
	evs, _ := chatEvents(t, h, "", "expire")
	id := approvalID(t, evs)
	// The store now reports the row expired while the decision errors. Unlike a
	// pending row, an expired row can never be accepted by the store.
	ov.failApprove, ov.getStatus = true, approval.Expired

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	ep, dp := terminal(t, raw)
	em := eventData(t, ep)
	if em["code"] != "approval_expired" || em["approval_committed"] != nil || em["decision"] != nil {
		t.Fatalf("expired payload = %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("expired decision kept pending: %s", ep.Data)
	}
	if dm := eventData(t, dp); dm["pending_approval"] != nil || dm["approval_committed"] != nil {
		t.Fatalf("expired done = %s", dp.Data)
	}
	if n := eventCount(events(t, raw), "tool_result"); n != 1 {
		t.Fatalf("expired call got %d tool results, want one error: %s", n, raw)
	}
	tr := find(t, events(t, raw), "tool_result")
	if eventData(t, tr)["ok"] != false {
		t.Fatalf("expired tool result reported success: %s", tr.Data)
	}

	// A second click on the same expired approval must not re-open a pending
	// loop: it is terminal again and pending stays empty.
	status, raw = postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("second approve status = %d body = %s", status, raw)
	}
	ep, _ = terminal(t, raw)
	if code := eventData(t, ep)["code"]; code != "approval_expired" {
		t.Fatalf("second approve = %s", ep.Data)
	}
}

func TestHTTPApprovalNotFoundIsTerminal(t *testing.T) {
	h := newHarness(t, newModel(t, text("ok")), nil)
	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"ap_missing","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	if code := eventData(t, ep)["code"]; code != "approval_not_found" {
		t.Fatalf("error = %s", ep.Data)
	}
}

func TestHTTPSecondApprovalCreateFailureKeepsFirstCommitted(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		toolCall("call_2", "file.write", fmt.Sprintf(`{"path":%q,"content":"b"}`, dir+"/b.txt")),
		text("done"))
	ov := &approvalOverride{failCreateAt: 2}
	h := newHarnessFull(t, dir, model, nil, func(a loop.Approvals) loop.Approvals {
		ov.Approvals = a
		return ov
	})
	evs, _ := chatEvents(t, h, "", "two writes")
	id := approvalID(t, evs)

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("error payload = %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("committed failure still carries a pending approval: %s", ep.Data)
	}
	if n := eventCount(events(t, raw), "tool_result"); n != 2 {
		t.Fatalf("tool results = %d, want first real + second error: %s", n, raw)
	}
	if h.mod.ran != 1 {
		t.Fatalf("second write ran: %d", h.mod.ran)
	}
}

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

func TestHTTPUpstreamFailureAfterCommitKeepsDecision(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")))
	model.failFrom = 1 // the request after the approved write is HTTP 500
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "write then fail")
	sid := doneSession(t, evs)
	id := approvalID(t, evs)

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("downstream failure lost the commit signal: %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("committed failure still carries pending: %s", ep.Data)
	}
	if n := eventCount(events(t, raw), "tool_result"); n != 1 {
		t.Fatalf("approved write has no real result: %s", raw)
	}
	if h.mod.ran != 1 {
		t.Fatalf("write ran %d times", h.mod.ran)
	}

	// A retry is an ordinary new request; it must not be treated as a repeat of
	// the consumed approval.
	_, raw = postTo(t, h.srv, "/chat", `{"message":"retry","session_id":"`+sid+`"}`)
	ep, _ = terminal(t, raw)
	if code := eventData(t, ep)["code"]; code == "approval_already_decided" {
		t.Fatalf("retry reused the approval: %s", ep.Data)
	}
}

func TestHTTPProviderDisabledAfterApprovalKeepsCommit(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, multiToolCall("file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt"), "call_", 2))
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "write then disable")
	id := approvalID(t, evs)

	ctx := context.Background()
	list, err := h.prov.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("providers = %+v err=%v", list, err)
	}
	off := false
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake", Enabled: &off}); err != nil {
		t.Fatalf("disable: %v", err)
	}

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("pick failure lost commit: %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("pick failure kept pending: %s", ep.Data)
	}
	if h.mod.ran != 1 {
		t.Fatalf("approved write ran %d times", h.mod.ran)
	}
	// resolveModel failed after the first result. The second call must still get
	// a coded tool result or the assistant message keeps orphan tool_calls.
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
	if strings.Join(ids, " ") != "call_0 call_1" {
		t.Fatalf("tool result ids = %v\n%s", ids, h.logs.String())
	}
	last := sess.Messages[len(sess.Messages)-1]
	if last.ToolCallID != "call_1" || !strings.Contains(last.Content, "provider_not_configured") {
		t.Fatalf("remaining call result = %s", last.Content)
	}
}

func TestHTTPProviderSwitchDuringApprovalUsesNewModel(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		toolCall("call_2", "file.write", fmt.Sprintf(`{"path":%q,"content":"b"}`, dir+"/b.txt")),
		text("done"))
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "switch during approval")
	sid := doneSession(t, evs)
	id := approvalID(t, evs)

	ctx := context.Background()
	list, err := h.prov.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("providers = %+v err=%v", list, err)
	}
	off := false
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake", Enabled: &off}); err != nil {
		t.Fatalf("disable A: %v", err)
	}
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake-b", Key: testKey}); err != nil {
		t.Fatalf("save B: %v", err)
	}

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	dm := eventData(t, find(t, events(t, raw), "done"))
	if dm["model"] != "fake-b" || dm["provider_id"] == "" {
		t.Fatalf("resume done model = %v", dm)
	}
	if dm["pending_approval"] == "" {
		t.Fatalf("second write did not wait for approval: %s", raw)
	}
	second := dm["pending_approval"].(string)

	status, raw = postTo(t, h.srv, "/approve", `{"approval_id":"`+second+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("second approve status = %d body = %s", status, raw)
	}
	dm = eventData(t, find(t, events(t, raw), "done"))
	if dm["model"] != "fake-b" {
		t.Fatalf("final done model = %v, want fake-b", dm["model"])
	}
	if sid == "" {
		t.Fatal("no session id")
	}
}
