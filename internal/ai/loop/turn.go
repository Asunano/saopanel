package loop

// One turn, and its resumption after a human decision.

import (
	"context"
	"strings"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
)

// Turn runs one user message.
func (r *Runner) Turn(ctx context.Context, sessionID string, in TurnInput, emit Emitter) (TurnResult, error) {
	if strings.TrimSpace(in.Message) == "" {
		return TurnResult{}, coded("args_invalid", "message is required")
	}
	s, ok := r.store.Get(sessionID)
	if !ok {
		s = r.store.Create(sessionID)
		// A new session may arrive with history from a stateless client.
		for _, m := range in.History {
			if m.Role != "system" && strings.TrimSpace(m.Content) != "" {
				s.Messages = append(s.Messages, client.Message{Role: m.Role, Content: m.Content})
			}
		}
	}
	if s.Pending != nil {
		// A second message cannot join a turn that is still waiting for a human.
		// This is a terminal frame, not a silent HTTP 200 with no events.
		return r.failTurn(ctx, s, emit, coded("approval_pending",
			"this session is waiting for approval %s", s.Pending.ApprovalID))
	}
	s.ApprovalCommitted = false
	s.ApprovalDecision = ""
	s.CallsThisTurn = 0
	s.ExtraTurnCalls = 0
	// One turn is 15 minutes of model and tool time; approval waiting is
	// excluded, so Resume resets this.
	s.Deadline = r.now().Add(r.limits.Turn)
	s.Messages = append(s.Messages, client.Message{Role: "user", Content: in.Message})
	r.store.Put(s)
	audit.Emit(ctx, audit.Event{Event: "ai.turn", Module: "ai", SessionID: s.ID,
		Extra: map[string]any{"calls_total": s.CallsTotal}})
	return r.run(ctx, s, emit)
}

// Resume continues a session after the human answered an approval. The wire
// contract has exactly two decisions; anything else is a programming error.
func (r *Runner) Resume(ctx context.Context, approvalID, decision string, emit Emitter) (TurnResult, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != "approve" && decision != "deny" {
		return TurnResult{}, coded("invalid_decision", "decision must be approve or deny")
	}
	s, ok := r.store.FindByApproval(approvalID)
	if !ok {
		return r.resumeMissing(ctx, approvalID, emit)
	}
	p := s.Pending
	// An approval belongs to the node it was proposed for. Rebind it before the
	// decision runs so a switch in another tab cannot silently retarget the
	// write (and a node that stayed selected keeps its result attributable).
	ctx = bindPendingNode(ctx, p)
	call := client.ToolCall{ID: p.CallID, Name: p.Tool, Args: p.Args}
	if cerr := r.applyDecision(ctx, s, p, decision, call, emit); cerr != nil {
		return r.decisionFailed(ctx, s, p, call, cerr, emit)
	}
	s.Pending = nil
	// The human thinking time does not count against the turn budget.
	s.Deadline = r.now().Add(r.limits.Turn)
	r.store.Put(s)
	// Resolve the provider again: the operator may have switched models while
	// the approval was waiting, and the rest of this batch must use the new one.
	if err := r.resolveModel(ctx, s); err != nil {
		// The current call already has its real result; the remaining calls do
		// not. Close the half-batch before ending so the assistant message never
		// keeps tool_calls without tool results.
		code, msg, _ := classifyError(err)
		r.failRemaining(ctx, s, emit, s.BatchIndex+1, code, msg)
		return r.failTurn(ctx, s, emit, err)
	}
	complete, err := r.advanceBatch(ctx, s, call, emit)
	if err != nil {
		return r.failTurn(ctx, s, emit, err)
	}
	if !complete {
		return r.suspend(ctx, s, emit)
	}
	return r.run(ctx, s, emit)
}

// bindPendingNode restores the approval's original node on the resume context.
func bindPendingNode(ctx context.Context, p *Pending) context.Context {
	if p == nil || p.Node == "" {
		return ctx
	}
	return nodehub.WithNodeID(ctx, p.Node)
}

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
	env, _ := r.invoker.Invoke(ctx, invoke.Request{
		Tool: p.Tool, Args: p.Args, Approval: p.Nonce, Actor: actorAI,
	})
	r.appendToolResult(ctx, s, emit, call, p.CardID, env.OK, renderEnvelope(env))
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
	switch status {
	case approval.Approved:
		env, _ := r.invoker.Invoke(ctx, invoke.Request{
			Tool: p.Tool, Args: p.Args, Approval: p.Nonce, Actor: actorAI,
		})
		r.appendToolResult(ctx, s, emit, call, p.CardID, env.OK, renderEnvelope(env))
	case approval.Used:
		// The decision was consumed by an earlier request. The tool result is
		// not recoverable, so this must not paint the card green.
		r.appendToolResult(ctx, s, emit, call, p.CardID, false,
			"approval was already used; the original tool result is unavailable")
	default:
		r.appendToolResult(ctx, s, emit, call, p.CardID, false, "user denied the operation")
	}
	msg := "approval " + p.ApprovalID + " was already " + string(status)
	r.failRemaining(ctx, s, emit, s.BatchIndex+1, CodeApprovalDecided, msg)
	s.Pending = nil
	return r.failTurn(ctx, s, emit, coded(CodeApprovalDecided, "%s", msg))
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

// resumeMissing answers a decision for a session that is already gone.
func (r *Runner) resumeMissing(ctx context.Context, approvalID string, emit Emitter) (TurnResult, error) {
	a, err := r.approvals.Get(ctx, approvalID)
	if err == nil {
		switch a.Status {
		case approval.Rejected:
			// The human decision itself is final even without the session. No
			// tool ran, so denied is the truthful card state.
			code := CodeApprovalDecided
			msg := "approval " + approvalID + " was already " + string(a.Status)
			decision := decisionOf(a.Status)
			emit(EventError, errorPayload{Code: code, Msg: msg, Committed: true, Decision: decision})
			emit(EventDone, donePayload{FinishReason: "error", Committed: true, Decision: decision})
			return TurnResult{Error: code, Committed: true, Decision: decision}, coded(code, "%s", msg)
		case approval.Approved, approval.Used, approval.Expired:
			// The row survived but the session/batch did not. For Approved the
			// tool was never executed; for Used its result is gone; for Expired
			// nothing was decided. None of these may report committed=true.
			code := CodeApprovalSessionLost
			if a.Status == approval.Expired {
				code = CodeApprovalExpired
			}
			msg := "approval " + approvalID + " is " + string(a.Status) +
				" but its session is gone; the tool result is unavailable"
			emit(EventError, errorPayload{Code: code, Msg: msg})
			emit(EventDone, donePayload{FinishReason: "error"})
			return TurnResult{Error: code}, coded(code, "%s", msg)
		}
	}
	code := CodeApprovalNotFound
	msg := "no session is waiting on " + approvalID
	emit(EventError, errorPayload{Code: code, Msg: msg})
	emit(EventDone, donePayload{FinishReason: "error"})
	return TurnResult{Error: code}, coded(code, "%s", msg)
}

// run is the loop itself: stream, execute or suspend, repeat.
func (r *Runner) run(ctx context.Context, s *Session, emit Emitter) (TurnResult, error) {
	// No provider is current until pick succeeds. Clearing first prevents a
	// disabled or failed provider from leaving the previous model in done.
	s.Model, s.Provider = "", ""
	toolList, err := r.toolList()
	if err != nil {
		return r.failTurn(ctx, s, emit, coded("tool_list_error", "%v", err))
	}
	p, err := r.pick(ctx, s)
	if err != nil {
		return r.failTurn(ctx, s, emit, err)
	}
	specs, wireNames := ToolSpecsAndNames(toolList)
	block := ToolBlock(toolList)

	for i := 0; i < maxModelCalls; i++ {
		if r.now().After(s.Deadline) {
			return r.failTurn(ctx, s, emit, coded(CodeTurnTimeout, "the turn exceeded %s", r.limits.Turn))
		}
		res, err := r.streamOnce(ctx, s, p, block, specs, emit)
		if err != nil {
			return r.failTurn(ctx, s, emit, err)
		}
		s.Tokens += res.Usage.Total
		if len(res.ToolCalls) == 0 {
			return r.finish(ctx, s, res, emit)
		}
		calls := normalizeToolCalls(s, res.ToolCalls)
		for i := range calls {
			if real, ok := wireNames[calls[i].Name]; ok {
				calls[i].WireName = calls[i].Name
				calls[i].Name = real
			}
		}
		s.Messages = append(s.Messages, client.Message{
			Role: "assistant", Content: res.Content, ReasoningContent: res.Reasoning,
			ToolCalls: client.AssistantToolCalls(calls),
		})
		startBatch(s, calls)
		complete, err := r.runBatch(ctx, s, emit)
		if err != nil {
			return r.failTurn(ctx, s, emit, err)
		}
		if !complete {
			return r.suspend(ctx, s, emit)
		}
	}
	return r.failTurn(ctx, s, emit, coded(CodeTurnLimit, "the model kept calling tools; turn stopped"))
}

// resolveModel repoints the session at the provider selected right now. It is
// called before a resumed batch advances, so an operator switch during approval
// is visible to the second approval and to done.model.
func (r *Runner) resolveModel(ctx context.Context, s *Session) error {
	s.Model, s.Provider = "", ""
	_, err := r.pick(ctx, s)
	return err
}

// finish ends a turn with an answer.
func (r *Runner) finish(ctx context.Context, s *Session, res client.Result, emit Emitter) (TurnResult, error) {
	s.Messages = append(s.Messages, client.Message{
		Role: "assistant", Content: res.Content, ReasoningContent: res.Reasoning,
	})
	r.store.Put(s)
	emit(EventDone, donePayload{
		FinishReason: res.FinishReason, Usage: res.Usage, Model: s.Model,
		ProviderID: s.Provider, ToolCalls: s.CallsTotal, SessionID: s.ID,
		Committed: s.ApprovalCommitted, Decision: s.ApprovalDecision,
	})
	r.auditSession(ctx, s, "", res.Usage.Total)
	return TurnResult{SessionID: s.ID, Model: s.Model, Provider: s.Provider,
		Tokens: s.Tokens, ToolCalls: s.CallsTotal, Committed: s.ApprovalCommitted,
		Decision: s.ApprovalDecision}, nil
}

// suspend ends the stream but not the turn: a human decides next.
func (r *Runner) suspend(ctx context.Context, s *Session, emit Emitter) (TurnResult, error) {
	r.store.Put(s)
	emit(EventDone, donePayload{
		FinishReason: "approval_required", Model: s.Model, ProviderID: s.Provider,
		ToolCalls: s.CallsTotal, SessionID: s.ID, Pending: s.Pending.ApprovalID,
		Committed: s.ApprovalCommitted, Decision: s.ApprovalDecision,
	})
	r.auditSession(ctx, s, "", s.Tokens)
	return TurnResult{SessionID: s.ID, Model: s.Model, Provider: s.Provider, Tokens: s.Tokens,
		ToolCalls: s.CallsTotal, Pending: s.Pending.ApprovalID,
		Committed: s.ApprovalCommitted, Decision: s.ApprovalDecision}, nil
}

// failTurn reports a coded error and ends the stream.
func (r *Runner) failTurn(ctx context.Context, s *Session, emit Emitter, err error) (TurnResult, error) {
	code, msg, retryAfter := classifyError(err)
	r.log.Warn("ai turn failed", "session", s.ID, "code", code)
	payload := errorPayload{Code: code, Msg: msg, Committed: s.ApprovalCommitted,
		Decision: s.ApprovalDecision, Provider: s.Provider}
	if retryAfter > 0 {
		payload.RetryAfterMS = retryAfter.Milliseconds()
	}
	if s.Pending != nil {
		payload.Pending = s.Pending.ApprovalID
	}
	emit(EventError, payload)
	done := donePayload{FinishReason: "error", Model: s.Model, ProviderID: s.Provider,
		ToolCalls: s.CallsTotal, SessionID: s.ID, Committed: s.ApprovalCommitted,
		Decision: s.ApprovalDecision}
	if s.Pending != nil {
		done.Pending = s.Pending.ApprovalID
	}
	emit(EventDone, done)
	r.auditSession(ctx, s, code, s.Tokens)
	return TurnResult{SessionID: s.ID, Model: s.Model, Provider: s.Provider, Tokens: s.Tokens,
		ToolCalls: s.CallsTotal, Error: code, Committed: s.ApprovalCommitted,
		Decision: s.ApprovalDecision}, err
}
