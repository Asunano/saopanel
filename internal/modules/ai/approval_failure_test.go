package ai

// The decision could not be recorded: the approval store fails, the reply is
// lost after the row was consumed, the row expired, or the id is unknown. Each
// case has one allowed answer, and "pretend it worked" is never one of them.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"saopanel/internal/ai/loop"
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
