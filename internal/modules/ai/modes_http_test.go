package ai

// Protocol tests for access modes, plan grants and conversation persistence.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/approval"
)

// grantRecordingApprovals wraps the real approval service and records the
// decisions the loop made, so the test can distinguish a human approval from
// a plan-minted automatic one.
type grantRecordingApprovals struct {
	ailp.Approvals
	mu       sync.Mutex
	creates  int
	approves []string
	by       []string
}

func (a *grantRecordingApprovals) Create(ctx context.Context, req approval.Request) (approval.Approval, error) {
	row, err := a.Approvals.Create(ctx, req)
	if err == nil {
		a.mu.Lock()
		a.creates++
		a.mu.Unlock()
	}
	return row, err
}

func (a *grantRecordingApprovals) Approve(ctx context.Context, id, by string) (approval.Approval, error) {
	row, err := a.Approvals.Approve(ctx, id, by)
	if err == nil {
		a.mu.Lock()
		a.approves = append(a.approves, id)
		a.by = append(a.by, by)
		a.mu.Unlock()
	}
	return row, err
}

func (a *grantRecordingApprovals) snapshot() (int, []string, []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.creates, append([]string{}, a.approves...), append([]string{}, a.by...)
}

func TestReadModeChatRefusesWriteWithoutApproval(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"x"}`, dir+"/a.txt")),
		text("无法写入"))
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"写文件","access_mode":"read"}`)
	evs := events(t, body)
	if hasEvent(evs, "approval_required") {
		t.Fatalf("read mode popped an approval: %s", body)
	}
	if h.mod.ran != 0 {
		t.Fatalf("read mode ran the write %d times", h.mod.ran)
	}
	var result struct {
		OK      bool   `json:"ok"`
		Summary string `json:"summary"`
	}
	decodeInto(t, find(t, evs, "tool_result"), &result)
	if result.OK || !strings.Contains(result.Summary, ailp.CodeModeReadOnly) {
		t.Fatalf("tool_result = %+v, want %s", result, ailp.CodeModeReadOnly)
	}
}

func TestPlanGrantCoversSecondWriteInSameTurn(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		toolCall("call_2", "file.write", fmt.Sprintf(`{"path":%q,"content":"b"}`, dir+"/b.txt")),
		text("都写好了"))
	rec := &grantRecordingApprovals{}
	h := newHarnessFull(t, dir, model, nil, func(a ailp.Approvals) ailp.Approvals {
		rec.Approvals = a
		return rec
	})

	_, body := h.post(t, "/chat", `{"message":"写两个文件"}`)
	evs := events(t, body)
	id := approvalID(t, evs)
	if h.mod.ran != 0 {
		t.Fatalf("write ran before approval: %d", h.mod.ran)
	}

	_, body = h.post(t, "/approve", `{"approval_id":"`+id+`","decision":"approve","scope":"turn"}`)
	evs = events(t, body)
	if hasEvent(evs, "approval_required") {
		t.Fatalf("second same-owner write popped another approval: %s", body)
	}
	if !hasEvent(evs, "grant") {
		t.Fatalf("scope=turn did not emit a grant event: %s", body)
	}
	var used struct {
		PlanID    string `json:"plan_id"`
		Tool      string `json:"tool"`
		Remaining int    `json:"remaining"`
	}
	decodeInto(t, find(t, evs, "grant_used"), &used)
	if used.PlanID != id || used.Tool != "file.write" || used.Remaining != 18 {
		t.Fatalf("grant_used = %+v, want plan %s remaining 18", used, id)
	}
	if h.mod.ran != 2 {
		t.Fatalf("writes ran %d times, want 2", h.mod.ran)
	}
	creates, approves, by := rec.snapshot()
	if creates != 2 || len(approves) != 2 {
		t.Fatalf("approval calls: creates=%d approves=%v", creates, approves)
	}
	if by[0] != "user" || by[1] != "plan:"+id {
		t.Fatalf("approval deciders = %v, want [user plan:%s]", by, id)
	}
}

func TestNewTurnClearsPlanGrant(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		text("第一轮完成"),
		toolCall("call_2", "file.write", fmt.Sprintf(`{"path":%q,"content":"b"}`, dir+"/b.txt")),
		text("第二轮完成"))
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"第一轮"}`)
	id1 := approvalID(t, events(t, body))
	_, body = h.post(t, "/approve", `{"approval_id":"`+id1+`","decision":"approve","scope":"turn"}`)
	sid := doneSession(t, events(t, body))
	if h.mod.ran != 1 {
		t.Fatalf("first turn ran %d writes", h.mod.ran)
	}

	_, body = h.post(t, "/chat", `{"message":"第二轮","session_id":"`+sid+`"}`)
	evs := events(t, body)
	if !hasEvent(evs, "approval_required") {
		t.Fatalf("a new turn reused the previous grant: %s", body)
	}
	if h.mod.ran != 1 {
		t.Fatalf("second turn write ran without approval: %d", h.mod.ran)
	}
}

func TestConversationAccessModePersists(t *testing.T) {
	model := newModel(t, text("好的"))
	h, _ := newHistoryHarness(t, model)

	status, body := h.post(t, "/chat", `{"message":"你好","access_mode":"read"}`)
	if status != 200 {
		t.Fatalf("chat = %d body=%s", status, body)
	}
	sid := doneSession(t, events(t, body))
	conv := conversation(t, h, sid)
	if conv.AccessMode != "read" {
		t.Fatalf("saved access_mode = %q, want read", conv.AccessMode)
	}

	// PUT changes the saved mode.
	status, raw := putConversation(t, h, sid,
		`{"title":"你好","model":"","provider":"","access_mode":"full","items":[{"id":1,"role":"user","text":"你好"}]}`)
	if status != 200 {
		t.Fatalf("put full = %d body=%s", status, raw)
	}
	if conv = conversation(t, h, sid); conv.AccessMode != "full" {
		t.Fatalf("access_mode after PUT = %q, want full", conv.AccessMode)
	}

	// A save with an empty/absent value keeps the stored column.
	status, raw = putConversation(t, h, sid,
		`{"title":"你好","model":"","provider":"","items":[{"id":1,"role":"user","text":"你好"}]}`)
	if status != 200 {
		t.Fatalf("put empty = %d body=%s", status, raw)
	}
	if conv = conversation(t, h, sid); conv.AccessMode != "full" {
		t.Fatalf("empty access_mode overwrote the stored value: %q", conv.AccessMode)
	}
	status, raw = putConversation(t, h, sid,
		`{"title":"你好","model":"","provider":"","access_mode":"","items":[{"id":1,"role":"user","text":"你好"}]}`)
	if status != 200 {
		t.Fatalf("put blank = %d body=%s", status, raw)
	}
	if conv = conversation(t, h, sid); conv.AccessMode != "full" {
		t.Fatalf("blank access_mode overwrote the stored value: %q", conv.AccessMode)
	}
}

func TestInvalidAccessModeIsRejected(t *testing.T) {
	h := newHarness(t, newModel(t, text("ok")), nil)
	status, body := h.post(t, "/chat", `{"message":"hi","access_mode":"root"}`)
	if status != 422 || !strings.Contains(body, "access_mode") {
		t.Fatalf("invalid access_mode = %d %s", status, body)
	}
	status, body = h.post(t, "/approve", `{"approval_id":"ap","decision":"approve","scope":"forever"}`)
	if status != 422 || !strings.Contains(body, "scope") {
		t.Fatalf("invalid scope = %d %s", status, body)
	}
}
