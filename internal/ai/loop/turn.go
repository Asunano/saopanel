package loop

// One turn, and its resumption after a human decision.
//
// The turn itself lives in turn_run.go and the approval decision in
// turn_decision.go; this file owns the entry points and the terminal frames.

import (
	"context"
	"strings"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/tool"
)

// Turn runs one user message.
func (r *Runner) Turn(ctx context.Context, sessionID string, in TurnInput, emit Emitter) (TurnResult, error) {
	if strings.TrimSpace(in.Message) == "" {
		return TurnResult{}, coded("args_invalid", "message is required")
	}
	// One executor per conversation. The HTTP layer usually pre-locks to answer
	// 409 before the stream opens; this is the authoritative check for every
	// other caller.
	release, err := r.acquireSession(ctx, sessionID)
	if err != nil {
		return TurnResult{}, err
	}
	defer release()
	s, ok := r.store.Get(sessionID)
	if !ok {
		s = r.store.Create(sessionID)
		// A new session may arrive with history from a stateless client. Tool
		// calls and tool results are kept: dropping them made a rebuilt session
		// believe it had never run a tool, so it re-ran the same inventory
		// (T-2). An empty Content is fine when the message carries tool calls.
		for _, m := range in.History {
			if m.Role == "system" {
				continue
			}
			if strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 &&
				strings.TrimSpace(m.ToolCallID) == "" {
				continue
			}
			s.Messages = append(s.Messages, m)
		}
	}
	if s.Pending != nil {
		// A second message cannot join a turn that is still waiting for a human.
		// This is a terminal frame, not a silent HTTP 200 with no events.
		return r.failTurn(ctx, s, emit, coded("approval_pending",
			"this session is waiting for approval %s", s.Pending.ApprovalID))
	}
	r.applyTurnModes(ctx, s, in)
	s.ApprovalCommitted = false
	s.ApprovalDecision = ""
	s.Attachments = in.Attachments
	s.CallsThisTurn = 0
	s.ExtraTurnCalls = 0
	// A new user message starts a new failure streak: the breaker is about one
	// answer's repeated attempts, not about the conversation's history.
	s.FailSig, s.FailTool, s.FailStreak = "", "", 0
	// One turn is 15 minutes of model and tool time; approval waiting is
	// excluded, so Resume resets this.
	s.Deadline = r.now().Add(r.limits.Turn)
	s.Messages = append(s.Messages, client.Message{Role: "user", Content: in.Message})
	r.store.Put(s)
	audit.Emit(ctx, audit.Event{Event: "ai.turn", Module: "ai", SessionID: s.ID,
		Extra: map[string]any{"calls_total": s.CallsTotal}})
	return r.run(ctx, s, emit)
}

// applyTurnModes applies the request's access/approval modes to the session.
// A new user message ends the previous turn's grant, and a mode switch drops
// it too: an authorization for the old reach must not carry over.
func (r *Runner) applyTurnModes(ctx context.Context, s *Session, in TurnInput) {
	s.Grant = nil
	oldMode := accessModeOf(s)
	newMode := oldMode
	if strings.TrimSpace(in.AccessMode) != "" {
		newMode = normalizeAccessMode(in.AccessMode)
	}
	if newMode != oldMode {
		auditAccessMode(ctx, s.ID, oldMode, newMode)
	}
	s.AccessMode = newMode
	s.ApprovalMode = normalizeApprovalMode(in.ApprovalMode)
}

// normalizeResumeDecision validates the two decision/scope fields of /approve.
func normalizeResumeDecision(decision, scope string) (string, string, *CodedError) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != "approve" && decision != "deny" {
		return "", "", coded("invalid_decision", "decision must be approve or deny")
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		scope = "call"
	}
	if scope != "call" && scope != "turn" {
		return "", "", coded("invalid_scope", "scope must be turn or call")
	}
	return decision, scope, nil
}

// Resume continues a session after the human answered an approval. The wire
// contract has exactly two decisions; anything else is a programming error.
func (r *Runner) Resume(ctx context.Context, approvalID, decision, scope string, emit Emitter) (TurnResult, error) {
	decision, scope, cerr := normalizeResumeDecision(decision, scope)
	if cerr != nil {
		return TurnResult{}, cerr
	}
	s, ok := r.store.FindByApproval(approvalID)
	if !ok {
		return r.resumeMissing(ctx, approvalID, emit)
	}
	// The decision must not run twice for one approval: a double click or a
	// retried /approve would otherwise execute the tool twice and write two tool
	// results for one call id (C-1).
	release, err := r.acquireSession(ctx, s.ID)
	if err != nil {
		return TurnResult{}, err
	}
	defer release()
	p := s.Pending
	if p == nil || p.ApprovalID != approvalID {
		// The decision landed between the lookup and the lock (the first click
		// finished while this one was waiting). The row's status is the truth
		// now; re-reading Pending here is what keeps the stale pointer from
		// being dereferenced.
		return r.resumeMissing(ctx, approvalID, emit)
	}
	// An approval belongs to the node it was proposed for. Rebind it before the
	// decision runs so a switch in another tab cannot silently retarget the
	// write (and a node that stayed selected keeps its result attributable).
	ctx = bindPendingNode(ctx, p)
	call := client.ToolCall{ID: p.CallID, Name: p.Tool, Args: p.Args}
	if cerr := r.applyDecision(ctx, s, p, decision, call, emit); cerr != nil {
		return r.decisionFailed(ctx, s, p, call, cerr, emit)
	}
	if decision == "approve" && scope == "turn" {
		r.establishGrant(ctx, s, p, emit)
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

// establishGrant records the turn-wide plan after a scope=turn approval. A
// destructive call never establishes a grant (it stays per-call), and a tool
// that is no longer registered cannot name an owner to grant.
func (r *Runner) establishGrant(ctx context.Context, s *Session, p *Pending, emit Emitter) {
	owner, t, ok := r.reg.FindTool(p.Tool)
	if !ok || t.Risk == tool.RiskDestructive {
		return
	}
	remaining := r.planLimit() - 1
	if remaining < 0 {
		remaining = 0
	}
	now := r.timeNow()
	g := &Grant{
		PlanID: p.ApprovalID, Owners: map[string]bool{owner: true},
		Remaining: remaining, Expires: now.Add(planGrantTTL),
	}
	s.Grant = g
	owners := sortedOwners(g.Owners)
	tools := r.grantTools(g.Owners)
	mode := accessModeOf(s)
	expires := g.Expires.UnixMilli()
	emit(EventGrant, grantPayload{
		PlanID: g.PlanID, Owners: owners, Tools: tools, Remaining: g.Remaining,
		Mode: mode, ExpiresAt: expires,
	})
	audit.Emit(ctx, audit.Event{
		Event: "ai.plan_granted", Module: "ai", SessionID: s.ID,
		Extra: map[string]any{
			"plan_id": g.PlanID, "owners": owners, "tools": tools,
			"remaining": g.Remaining, "mode": mode, "expires_at": expires,
		},
	})
}

// ClearGrant drops a session's active grant, e.g. after a mode switch through
// the conversation API.
func (r *Runner) ClearGrant(sessionID string) {
	if r == nil || r.store == nil || sessionID == "" {
		return
	}
	s, ok := r.store.Get(sessionID)
	if !ok || s.Grant == nil {
		return
	}
	s.Grant = nil
	r.store.Put(s)
}

// bindPendingNode restores the approval's original node on the resume context.
func bindPendingNode(ctx context.Context, p *Pending) context.Context {
	if p == nil || p.Node == "" {
		return ctx
	}
	return nodehub.WithNodeID(ctx, p.Node)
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
