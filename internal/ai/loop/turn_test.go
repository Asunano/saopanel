package loop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
)

type loopApprovals struct {
	approveErr error
	rejectErr  error
	row        approval.Approval
	getErr     error
	createErr  error
}

func (a *loopApprovals) Create(context.Context, approval.Request) (approval.Approval, error) {
	if a.createErr != nil {
		return approval.Approval{}, a.createErr
	}
	return approval.Approval{ID: "ap_new", Nonce: "nonce"}, nil
}

func (a *loopApprovals) Approve(context.Context, string, string) (approval.Approval, error) {
	return approval.Approval{}, a.approveErr
}

func (a *loopApprovals) Reject(context.Context, string, string, string) (approval.Approval, error) {
	return approval.Approval{}, a.rejectErr
}

func (a *loopApprovals) Get(context.Context, string) (approval.Approval, error) {
	return a.row, a.getErr
}

type loopInvoker struct{ calls int }

func (i *loopInvoker) Invoke(context.Context, invoke.Request) (invoke.Envelope, int) {
	i.calls++
	return invoke.Envelope{OK: true, Data: map[string]any{"ok": true}}, 0
}

type captured struct {
	name string
	data any
}

func newLoop(approvals Approvals, invoker Invoker) *Runner {
	return &Runner{
		approvals: approvals,
		invoker:   invoker,
		store:     NewStore(time.Minute),
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:       time.Now,
		limits:    DefaultLimits(),
	}
}

func capture() (Emitter, *[]captured) {
	out := &[]captured{}
	return func(name string, data any) { *out = append(*out, captured{name, data}) }, out
}

func pendingSession(r *Runner) (*Session, *Pending) {
	s := r.store.Create("sess_test")
	s.Messages = append(s.Messages, client.Message{Role: "user", Content: "go"})
	batch := []client.ToolCall{
		{ID: "call_1", Name: "file.write", Args: json.RawMessage(`{"path":"/tmp/a","content":"x"}`)},
		{ID: "call_2", Name: "file.write", Args: json.RawMessage(`{"path":"/tmp/b","content":"y"}`)},
	}
	s.Messages = append(s.Messages, client.Message{
		Role: "assistant", ToolCalls: client.AssistantToolCalls(batch),
	})
	s.Batch, s.BatchIndex = batch, 0
	p := &Pending{ApprovalID: "ap_1", Nonce: "n_1", CallID: "call_1",
		CardID: "card_1", Tool: "file.write", Args: batch[0].Args}
	s.Pending = p
	return s, p
}

func TestTurnWithPendingEmitsErrorAndDone(t *testing.T) {
	r := newLoop(&loopApprovals{}, &loopInvoker{})
	s, _ := pendingSession(r)
	emit, evs := capture()
	_, err := r.Turn(context.Background(), s.ID, TurnInput{Message: "again"}, emit)
	if err == nil {
		t.Fatal("Turn with pending returned nil")
	}
	counts := map[string]int{}
	for _, e := range *evs {
		counts[e.name]++
	}
	if counts[EventError] != 1 || counts[EventDone] != 1 {
		t.Fatalf("terminal frames = %+v", counts)
	}
	done := (*evs)[1].data.(donePayload)
	if done.Pending != "ap_1" || done.FinishReason != "error" {
		t.Fatalf("done = %+v", done)
	}
}

func TestResumeDecisionFailureKeepsPending(t *testing.T) {
	a := &loopApprovals{approveErr: errors.New("store unavailable"),
		row: approval.Approval{ID: "ap_1", Status: approval.Pending}}
	r := newLoop(a, &loopInvoker{})
	s, _ := pendingSession(r)
	emit, evs := capture()
	_, err := r.Resume(context.Background(), "ap_1", "approve", "call", emit)
	if err == nil {
		t.Fatal("Resume returned nil")
	}
	if len(*evs) != 2 {
		t.Fatalf("frames = %+v", *evs)
	}
	ep := (*evs)[0].data.(errorPayload)
	if ep.Code != "approval_decision_failed" || ep.Pending != "ap_1" || ep.Committed {
		t.Fatalf("error = %+v", ep)
	}
	if s.Pending == nil || len(s.Batch) != 2 || s.ApprovalCommitted {
		t.Fatalf("session mutated: pending=%v batch=%d committed=%v", s.Pending, len(s.Batch), s.ApprovalCommitted)
	}
	if len(s.Messages) != 2 {
		t.Fatalf("a failed decision wrote a tool result: %d messages", len(s.Messages))
	}
}

func TestResumeAlreadyRejectedSettlesWithoutSecondRun(t *testing.T) {
	a := &loopApprovals{approveErr: errors.New("conflict"),
		row: approval.Approval{ID: "ap_1", Status: approval.Rejected}}
	inv := &loopInvoker{}
	r := newLoop(a, inv)
	s, _ := pendingSession(r)
	emit, evs := capture()
	_, err := r.Resume(context.Background(), "ap_1", "approve", "call", emit)
	if err == nil {
		t.Fatal("Resume returned nil")
	}
	counts := map[string]int{}
	var ep errorPayload
	for _, e := range *evs {
		counts[e.name]++
		if e.name == EventError {
			ep = e.data.(errorPayload)
		}
	}
	if counts[EventError] != 1 || counts[EventDone] != 1 {
		t.Fatalf("terminal frames = %+v", counts)
	}
	if ep.Code != CodeApprovalDecided || ep.Decision != "denied" || !ep.Committed {
		t.Fatalf("error = %+v", ep)
	}
	if inv.calls != 0 {
		t.Fatalf("a rejected approval ran the tool %d times", inv.calls)
	}
	if s.Pending != nil || s.Batch != nil {
		t.Fatalf("pending/batch not cleared")
	}
	var ids []string
	for _, m := range s.Messages {
		if m.Role == "tool" {
			ids = append(ids, m.ToolCallID)
		}
	}
	if strings.Join(ids, ",") != "call_1,call_2" {
		t.Fatalf("tool ids = %v", ids)
	}
}

func TestResumeMissingApprovedOrExpiredIsNotCommitted(t *testing.T) {
	cases := []struct {
		status approval.Status
		code   string
	}{
		{approval.Approved, CodeApprovalSessionLost},
		{approval.Expired, CodeApprovalExpired},
		{approval.Used, CodeApprovalSessionLost},
	}
	for _, tc := range cases {
		t.Run(string(tc.status), func(t *testing.T) {
			a := &loopApprovals{row: approval.Approval{ID: "ap_lost", Status: tc.status}}
			r := newLoop(a, &loopInvoker{})
			emit, evs := capture()
			_, err := r.Resume(context.Background(), "ap_lost", "approve", "call", emit)
			if err == nil {
				t.Fatal("Resume returned nil")
			}
			if len(*evs) != 2 {
				t.Fatalf("frames = %+v", *evs)
			}
			ep := (*evs)[0].data.(errorPayload)
			if ep.Code != tc.code || ep.Committed || ep.Decision != "" {
				t.Fatalf("error = %+v", ep)
			}
			dp := (*evs)[1].data.(donePayload)
			if dp.Committed || dp.Decision != "" {
				t.Fatalf("done = %+v", dp)
			}
		})
	}
}

func TestAlreadyDecidedUsedResultIsNotOK(t *testing.T) {
	a := &loopApprovals{approveErr: errors.New("conflict"),
		row: approval.Approval{ID: "ap_1", Status: approval.Used}}
	r := newLoop(a, &loopInvoker{})
	s, _ := pendingSession(r)
	emit, evs := capture()
	_, err := r.Resume(context.Background(), "ap_1", "approve", "call", emit)
	if err == nil {
		t.Fatal("Resume returned nil")
	}
	var results []toolResultPayload
	for _, e := range *evs {
		if e.name == EventToolResult {
			results = append(results, e.data.(toolResultPayload))
		}
	}
	if len(results) != 2 {
		t.Fatalf("tool results = %+v", results)
	}
	if results[0].ID != "call_1" || results[0].OK || !strings.Contains(results[0].Summary, "unavailable") {
		t.Fatalf("used result = %+v", results[0])
	}
	if results[1].ID != "call_2" || results[1].OK {
		t.Fatalf("remaining result = %+v", results[1])
	}
	if s.Pending != nil || s.Batch != nil {
		t.Fatalf("used decision left pending/batch")
	}
}

func TestFailBatchFillsCurrentAndRemainingCalls(t *testing.T) {
	r := newLoop(&loopApprovals{}, &loopInvoker{})
	s := r.store.Create("sess_batch")
	calls := []client.ToolCall{
		{ID: "call_1", Name: "file.read"},
		{ID: "call_2", Name: "file.read"},
		{ID: "call_3", Name: "file.read"},
	}
	s.Messages = append(s.Messages, client.Message{Role: "assistant", ToolCalls: client.AssistantToolCalls(calls)})
	s.Batch, s.BatchIndex = calls, 1
	emit, _ := capture()
	r.failBatch(context.Background(), s, emit, coded(CodeTurnLimit, "over budget"))
	var ids []string
	for _, m := range s.Messages {
		if m.Role != "tool" {
			continue
		}
		ids = append(ids, m.ToolCallID)
		if !strings.Contains(m.Content, `"error":"`+CodeTurnLimit+`"`) {
			t.Fatalf("tool result is not structured: %s", m.Content)
		}
	}
	if strings.Join(ids, ",") != "call_2,call_3" {
		t.Fatalf("tool ids = %v", ids)
	}
	if s.Batch != nil || s.BatchIndex != 0 {
		t.Fatalf("batch not cleared")
	}
}
