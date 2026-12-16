package loop

// The approval decision: what the human's answer commits, and what happens
// when the answer lands on a row that is already gone or already used.

import (
	"context"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
)

// applyDecision commits the human answer. The committed flags are set before
// any downstream step, so every later failure can tell the browser not to rewind
// the card.
func (r *Runner) applyDecision(ctx context.Context, s *Session, p *Pending,
	decision string, call client.ToolCall, emit Emitter) *CodedError {
	if decision == "deny" {
		if _, err := r.approvals.Reject(ctx, p.ApprovalID, actorUser, "denied in chat"); err != nil {
			return coded("approval_decision_failed", "%v", err)
		}
		s.ApprovalCommitted, s.ApprovalDecision = true, "denied"
		r.auditDecision(ctx, s, p.ApprovalID, p.Tool, "denied")
		r.appendToolResult(ctx, s, emit, call, p.CardID, false, "user denied the operation")
		return nil
	}
	if _, err := r.approvals.Approve(ctx, p.ApprovalID, actorUser); err != nil {
		return coded("approval_decision_failed", "%v", err)
	}
	s.ApprovalCommitted, s.ApprovalDecision = true, "approved"
	r.auditDecision(ctx, s, p.ApprovalID, p.Tool, "approved")
	env, _ := r.invoker.Invoke(ctx, withAllowRoots(s, invoke.Request{
		Tool: p.Tool, Args: p.Args, Approval: p.Nonce, Actor: actorAI,
	}))
	r.appendToolResult(ctx, s, emit, call, p.CardID, env.OK, renderEnvelope(env))
	r.noteOutcome(s, call, env.OK, envelopeCode(env))
	return nil
}

// decisionFailed is the only place that decides whether a failed Approve/Reject
// actually committed. A row that is still Pending keeps the batch and can be
// retried; an Expired row is terminal because the store will never accept it.
func (r *Runner) decisionFailed(ctx context.Context, s *Session, p *Pending,
	call client.ToolCall, cause *CodedError, emit Emitter) (TurnResult, error) {
	a, err := r.approvals.Get(ctx, p.ApprovalID)
	if err == nil && a.Status == approval.Expired {
		code := CodeApprovalExpired
		msg := "approval " + p.ApprovalID + " expired; the operation was not executed"
		// The approval is not committed and the store will keep refusing it.
		// Close every call instead of leaving a pending card that cannot retry.
		r.failRemaining(ctx, s, emit, s.BatchIndex, code, msg)
		s.ApprovalCommitted, s.ApprovalDecision = false, ""
		return r.failTurn(ctx, s, emit, coded(code, "%s", msg))
	}
	if err == nil && a.Status != approval.Pending {
		return r.alreadyDecided(ctx, s, p, call, a.Status, emit)
	}
	// Pending or unknown after the error: the decision did not land. Preserve
	// Pending and Batch so the same call can be retried.
	return r.failTurn(ctx, s, emit, cause)
}

// alreadyDecided settles a row another request already answered. It never runs
// the tool a second time for a used row, and it fills every remaining call so
// the assistant message is not left with orphan tool_calls.
func (r *Runner) alreadyDecided(ctx context.Context, s *Session, p *Pending,
	call client.ToolCall, status approval.Status, emit Emitter) (TurnResult, error) {
	decision := decisionOf(status)
	s.ApprovalCommitted, s.ApprovalDecision = true, decision
	code := CodeApprovalDecided
	switch status {
	case approval.Approved:
		if s.Pending != p {
			// The batch moved on while this decision was being recorded, so
			// another request owns the result. Never run the tool a second time
			// for one call id: the next provider request would reject the
			// duplicate tool response.
			code = CodeApprovalInProgress
			r.appendToolResult(ctx, s, emit, call, p.CardID, false,
				"error "+CodeApprovalInProgress+
					": 该审批由另一个请求执行，本次没有重复执行")
			break
		}
		// invoke's gate consumes the nonce before it runs, so an Approved row
		// proves the tool has not executed yet. Resume holds the session lock,
		// so no other request can be executing it either: this is the
		// "approval recorded, reply lost" case, and refusing to run would
		// silently drop a write a human already approved. It runs exactly once,
		// here.
		env, _ := r.invoker.Invoke(ctx, withAllowRoots(s, invoke.Request{
			Tool: p.Tool, Args: p.Args, Approval: p.Nonce, Actor: actorAI,
		}))
		r.appendToolResult(ctx, s, emit, call, p.CardID, env.OK, renderEnvelope(env))
		r.noteOutcome(s, call, env.OK, envelopeCode(env))
	case approval.Used:
		// The decision was consumed by an earlier request. The tool result is
		// not recoverable, so this must not paint the card green.
		r.appendToolResult(ctx, s, emit, call, p.CardID, false,
			"approval was already used; the original tool result is unavailable")
	default:
		r.appendToolResult(ctx, s, emit, call, p.CardID, false, "user denied the operation")
	}
	msg := "approval " + p.ApprovalID + " was already " + string(status)
	r.failRemaining(ctx, s, emit, s.BatchIndex+1, code, msg)
	s.Pending = nil
	return r.failTurn(ctx, s, emit, coded(code, "%s", msg))
}

func decisionOf(status approval.Status) string {
	switch status {
	case approval.Rejected:
		return "denied"
	case approval.Approved, approval.Used:
		return "approved"
	default:
		return ""
	}
}
