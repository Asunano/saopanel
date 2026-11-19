package loop

// One turn, and its resumption after a human decision.

import (
	"context"
	"strings"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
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
		return TurnResult{}, coded("approval_pending", "this session is waiting for approval %s", s.Pending.ApprovalID)
	}
	s.CallsThisTurn = 0
	// One turn is 90s of model and tool time; approval waiting is excluded, so
	// Resume resets this.
	s.Deadline = r.now().Add(r.limits.Turn)
	s.Messages = append(s.Messages, client.Message{Role: "user", Content: in.Message})
	r.store.Put(s)
	audit.Emit(ctx, audit.Event{Event: "ai.turn", Module: "ai", SessionID: s.ID,
		Extra: map[string]any{"calls_total": s.CallsTotal}})
	return r.run(ctx, s, emit)
}

// Resume continues a session after the human answered an approval.
func (r *Runner) Resume(ctx context.Context, approvalID, decision string, emit Emitter) (TurnResult, error) {
	s, ok := r.store.FindByApproval(approvalID)
	if !ok {
		// Nothing to resume. Distinguish "already answered" from "never
		// existed": the first is a double click, the second a stale id, and the
		// UI says different things for each. Either way nothing executes twice:
		// the decision is only reachable through the session's pending call.
		err := r.decidedOrMissing(ctx, approvalID)
		emit(EventError, errorPayload{Code: err.Code, Msg: err.Msg})
		emit(EventDone, donePayload{FinishReason: "error"})
		return TurnResult{}, err
	}
	p := s.Pending
	call := client.ToolCall{ID: p.CallID, Name: p.Tool, Args: p.Args}

	if strings.EqualFold(decision, "deny") || strings.EqualFold(decision, "reject") {
		if _, err := r.approvals.Reject(ctx, approvalID, actorUser, "denied in chat"); err != nil {
			return TurnResult{}, coded("approval_decision_failed", "%v", err)
		}
		r.auditDecision(ctx, s, approvalID, p.Tool, "denied")
		r.appendToolResult(ctx, s, emit, call, false, "user denied the operation")
	} else {
		if _, err := r.approvals.Approve(ctx, approvalID, actorUser); err != nil {
			return TurnResult{}, coded("approval_decision_failed", "%v", err)
		}
		r.auditDecision(ctx, s, approvalID, p.Tool, "approved")
		env, _ := r.invoker.Invoke(ctx, invoke.Request{
			Tool: p.Tool, Args: p.Args, Approval: p.Nonce, Actor: actorAI,
		})
		r.appendToolResult(ctx, s, emit, call, env.OK, renderEnvelope(env))
	}

	s.Pending = nil
	// The human thinking time does not count against the turn budget.
	s.Deadline = r.now().Add(r.limits.Turn)
	r.store.Put(s)
	return r.run(ctx, s, emit)
}

// decidedOrMissing turns a missing session into the right coded error.
func (r *Runner) decidedOrMissing(ctx context.Context, approvalID string) *CodedError {
	a, err := r.approvals.Get(ctx, approvalID)
	if err == nil && a.Status != approval.Pending {
		return coded(CodeApprovalDecided, "approval %s was already %s", approvalID, a.Status)
	}
	return coded(CodeApprovalNotFound, "no session is waiting on %s", approvalID)
}

// run is the loop itself: stream, execute or suspend, repeat.
func (r *Runner) run(ctx context.Context, s *Session, emit Emitter) (TurnResult, error) {
	toolList, err := r.toolList()
	if err != nil {
		return r.failTurn(ctx, s, emit, coded("tool_list_error", "%v", err))
	}
	p, err := r.pick(ctx, s)
	if err != nil {
		return r.failTurn(ctx, s, emit, err)
	}
	specs := ToolSpecs(toolList)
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
		s.Messages = append(s.Messages, client.Message{
			Role: "assistant", Content: res.Content, ToolCalls: client.AssistantToolCalls(res.ToolCalls),
		})
		for _, call := range res.ToolCalls {
			pending, err := r.handleCall(ctx, s, call, emit)
			if err != nil {
				return r.failTurn(ctx, s, emit, err)
			}
			if pending {
				return r.suspend(ctx, s, emit)
			}
		}
	}
	return r.failTurn(ctx, s, emit, coded(CodeTurnLimit, "the model kept calling tools; turn stopped"))
}

// finish ends a turn with an answer.
func (r *Runner) finish(ctx context.Context, s *Session, res client.Result, emit Emitter) (TurnResult, error) {
	s.Messages = append(s.Messages, client.Message{Role: "assistant", Content: res.Content})
	r.store.Put(s)
	emit(EventDone, donePayload{
		FinishReason: res.FinishReason, Usage: res.Usage, Model: s.Model,
		ToolCalls: s.CallsTotal, SessionID: s.ID,
	})
	r.auditSession(ctx, s, "", res.Usage.Total)
	return TurnResult{SessionID: s.ID, Model: s.Model, Tokens: s.Tokens, ToolCalls: s.CallsTotal}, nil
}

// suspend ends the stream but not the turn: a human decides next.
func (r *Runner) suspend(ctx context.Context, s *Session, emit Emitter) (TurnResult, error) {
	r.store.Put(s)
	emit(EventDone, donePayload{
		FinishReason: "approval_required", Model: s.Model,
		ToolCalls: s.CallsTotal, SessionID: s.ID, Pending: s.Pending.ApprovalID,
	})
	r.auditSession(ctx, s, "", s.Tokens)
	return TurnResult{SessionID: s.ID, Model: s.Model, Tokens: s.Tokens,
		ToolCalls: s.CallsTotal, Pending: s.Pending.ApprovalID}, nil
}

// failTurn reports a coded error and ends the stream.
func (r *Runner) failTurn(ctx context.Context, s *Session, emit Emitter, err error) (TurnResult, error) {
	code, msg, retryAfter := classifyError(err)
	r.log.Warn("ai turn failed", "session", s.ID, "code", code)
	payload := errorPayload{Code: code, Msg: msg}
	if retryAfter > 0 {
		payload.RetryAfterMS = retryAfter.Milliseconds()
	}
	emit(EventError, payload)
	emit(EventDone, donePayload{FinishReason: "error", Model: s.Model,
		ToolCalls: s.CallsTotal, SessionID: s.ID})
	r.auditSession(ctx, s, code, s.Tokens)
	return TurnResult{SessionID: s.ID, Model: s.Model, Tokens: s.Tokens,
		ToolCalls: s.CallsTotal, Error: code}, err
}
