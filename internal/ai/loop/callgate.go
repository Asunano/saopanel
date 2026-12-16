package loop

// Per-call policy gates: mode checks, path roots, refusals, and the plan-grant
// auto-approval path.

import (
	"context"
	"encoding/json"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/pkg/tool"
)

// refuseCall turns a pre-execution refusal into a tool result. A refused call
// is not a dead turn: the model can read the reason and try something else.
func (r *Runner) refuseCall(ctx context.Context, s *Session, call client.ToolCall,
	cardID string, err error, emit Emitter) bool {
	r.appendToolResult(ctx, s, emit, call, cardID, false, err.Error())
	code, _, _ := classifyError(err)
	r.noteOutcome(s, call, false, code)
	return false
}

// checkAccessMode enforces the session's read/workspace/full policy before an
// approval is ever minted. Mode refusals are tool results, not popups.
func (r *Runner) checkAccessMode(s *Session, owner string, t tool.Tool) error {
	switch accessModeOf(s) {
	case accessRead:
		if t.Risk != tool.RiskRead {
			return coded(CodeModeReadOnly,
				"当前是仅查看模式（read），不允许执行写操作 %s；请让用户切换到「站点与文件」或「完全权限」模式后再试",
				t.Name)
		}
	case accessWorkspace:
		if t.Risk == tool.RiskDestructive {
			return coded(CodeModeDestructiveDenied,
				"当前是「站点与文件」（workspace）模式，破坏性操作 %s 已被拒绝；请在「完全权限」模式下逐次确认",
				t.Name)
		}
		if t.Risk != tool.RiskRead && !workspaceOwnerAllowed(owner) {
			return coded(CodeModeWorkspaceDenied,
				"当前是「站点与文件」（workspace）模式，只允许 site.* 和 files.* 写工具；%s 属于模块 %s，请改用站点/文件工具，或让用户切换到「完全权限」模式",
				t.Name, owner)
		}
	}
	return nil
}

// resolveTool applies the turn catalogue and module gates.
func (r *Runner) resolveTool(s *Session, name string) (string, tool.Tool, error) {
	if s != nil && s.Allowed != nil && !s.Allowed[name] {
		return "", tool.Tool{}, coded(CodeToolNotAllowed, "the assistant may not call %q in this turn (its skill is disabled)", name)
	}
	owner, t, ok := r.reg.FindTool(name)
	if !ok {
		return "", tool.Tool{}, coded(CodeToolNotAllowed, "the assistant may not call %q", name)
	}
	if r.reg.IsDisabled(owner) {
		return "", tool.Tool{}, coded(CodeModuleDisabled, "module %q is disabled", owner)
	}
	return owner, t, nil
}

// checkPathRoots holds declared path arguments inside the module roots, except
// in full mode where the loop passes AllowRoots ["/"] and the agent's policy is
// the final boundary.
func (r *Runner) checkPathRoots(s *Session, owner string, t tool.Tool, args json.RawMessage) error {
	if len(t.PathParams) == 0 {
		return nil
	}
	if accessModeOf(s) == accessFull {
		return nil
	}
	roots := r.expandRoots(owner)
	if len(roots) == 0 {
		return coded("tool_roots_undeclared",
			"module %q declares no roots, so %q cannot be checked", owner, t.Name)
	}
	for _, p := range invoke.PathArgs(t, args) {
		if !withinAny(p, roots) {
			return coded(CodeOutsideRoots, "%s",
				invoke.OutsideRootsMessage(p, owner+"'s declared roots", roots))
		}
	}
	return nil
}

// runGrantedCall executes a call covered by the turn's plan grant. It still
// mints and consumes one exact-parameter approval row so invoke/agent keep the
// one-call-one-nonce contract and the audit trail stays per-call.
func (r *Runner) runGrantedCall(ctx context.Context, s *Session, call client.ToolCall,
	cardID string, t tool.Tool, g *Grant, emit Emitter) (bool, error) {
	a, err := r.approvals.Create(ctx, approval.Request{
		Tool: call.Name, ArgsHash: approval.HashArgs(call.Name, call.Args),
		Risk: t.Risk.String(), Actor: actorAI, Reason: "AI 计划授权 " + g.PlanID,
	})
	if err != nil {
		return false, coded("approval_create_failed", "%v", err)
	}
	if _, err := r.approvals.Approve(ctx, a.ID, "plan:"+g.PlanID); err != nil {
		return false, coded("approval_decision_failed", "%v", err)
	}
	s.ApprovalIDs = append(s.ApprovalIDs, a.ID)
	env, _ := r.invoker.Invoke(ctx, withAllowRoots(s, invoke.Request{
		Tool: call.Name, Args: call.Args, Approval: a.Nonce, Actor: actorAI,
	}))
	g.Remaining--
	if g.Remaining < 0 {
		g.Remaining = 0
	}
	emit(EventGrantUsed, grantUsedPayload{PlanID: g.PlanID, Tool: call.Name, Remaining: g.Remaining})
	r.appendToolResult(ctx, s, emit, call, cardID, env.OK, renderEnvelope(env))
	r.noteOutcome(s, call, env.OK, envelopeCode(env))
	return false, nil
}
