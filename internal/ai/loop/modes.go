package loop

// Access modes and plan grants: when a tool may run, and how one human
// approval can cover the rest of a turn without weakening the per-call
// approval protocol.

import (
	"context"
	"sort"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/pkg/tool"
)

const (
	accessRead      = "read"
	accessWorkspace = "workspace"
	accessFull      = "full"

	approvalPlan = "plan"
	approvalAsk  = "ask"

	// planGrantTTL bounds a turn-wide grant. Waiting for a human does not
	// extend it, and a new user message clears it anyway.
	planGrantTTL = 15 * time.Minute
	// planGrantCap caps the automatic calls one plan can cover.
	planGrantCap = 20
)

// normalizeAccessMode maps blank or unknown input to the default workspace.
func normalizeAccessMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case accessRead, accessWorkspace, accessFull:
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return accessWorkspace
	}
}

// validAccessMode reports whether s names one of the three modes.
func validAccessMode(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case accessRead, accessWorkspace, accessFull:
		return true
	}
	return false
}

// normalizeApprovalMode maps anything other than ask to the default plan.
func normalizeApprovalMode(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), approvalAsk) {
		return approvalAsk
	}
	return approvalPlan
}

func accessModeOf(s *Session) string {
	if s == nil {
		return accessWorkspace
	}
	return normalizeAccessMode(s.AccessMode)
}

func approvalModeOf(s *Session) string {
	if s == nil {
		return approvalPlan
	}
	return normalizeApprovalMode(s.ApprovalMode)
}

// workspaceOwnerAllowed reports the owners whose write tools stay available in
// workspace mode. "file" is the legacy test provider name; production tools are
// owned by "files" and "site".
func workspaceOwnerAllowed(owner string) bool {
	return owner == "site" || owner == "files" || owner == "file"
}

// allowRoots returns the per-call root override for the session's mode.
func allowRootsOf(s *Session) []string {
	if s != nil && accessModeOf(s) == accessFull {
		return []string{"/"}
	}
	return nil
}

// withAllowRoots attaches the full-mode override to an invoke request.
func withAllowRoots(s *Session, req invoke.Request) invoke.Request {
	if roots := allowRootsOf(s); len(roots) > 0 {
		req.AllowRoots = roots
	}
	return req
}

// timeNow keeps tests that build a Runner literal without a clock working.
func (r *Runner) timeNow() time.Time {
	if r != nil && r.now != nil {
		return r.now()
	}
	return time.Now()
}

// planLimit is min(PerTurn, 20): one plan never grants more calls than the
// turn budget permits, and never more than the plan dialog advertises.
func (r *Runner) planLimit() int {
	n := planGrantCap
	if r != nil && r.limits.PerTurn > 0 && r.limits.PerTurn < n {
		n = r.limits.PerTurn
	}
	return n
}

// activeGrant returns the grant covering owner if it is still live.
func (r *Runner) activeGrant(s *Session, owner string) *Grant {
	if s == nil || s.Grant == nil {
		return nil
	}
	g := s.Grant
	if g.Remaining <= 0 || !g.Owners[owner] {
		return nil
	}
	if !r.timeNow().Before(g.Expires) {
		return nil
	}
	return g
}

// ownerTools lists a module's non-destructive tools in registration order.
// Destructive tools never join a plan.
func (r *Runner) ownerTools(owner string) []string {
	owners := map[string]bool{owner: true}
	return r.grantTools(owners)
}

// grantTools lists the non-destructive, grantable tools under any granted
// owner. Destructive tools and NoGrant tools (cmd.run) never join a plan.
func (r *Runner) grantTools(owners map[string]bool) []string {
	out := make([]string, 0)
	if r == nil || r.reg == nil || len(owners) == 0 {
		return out
	}
	for _, name := range r.reg.ToolNames() {
		owner, t, ok := r.reg.FindTool(name)
		if !ok || !owners[owner] || t.Risk == tool.RiskDestructive || t.NoGrant {
			continue
		}
		out = append(out, name)
	}
	return out
}

func sortedOwners(owners map[string]bool) []string {
	out := make([]string, 0, len(owners))
	for owner := range owners {
		out = append(out, owner)
	}
	sort.Strings(out)
	return out
}

// approvalPlanFor builds the plan offer carried by an approval frame. It is
// absent in ask mode and for destructive tools, which are always per-call.
func (r *Runner) approvalPlanFor(s *Session, toolName, risk, approvalID string) *approvalPlanPayload {
	if approvalModeOf(s) != approvalPlan || risk == tool.RiskDestructive.String() {
		return nil
	}
	owner := ""
	if r != nil && r.reg != nil {
		if o, _, ok := r.reg.FindTool(toolName); ok {
			owner = o
		}
	}
	tools := []string{}
	if owner != "" {
		tools = r.ownerTools(owner)
	}
	return &approvalPlanPayload{
		PlanID:    approvalID,
		Scope:     "turn",
		Tools:     tools,
		Remaining: r.planLimit(),
		Mode:      accessModeOf(s),
		ExpiresAt: r.timeNow().Add(planGrantTTL).UnixMilli(),
	}
}

// auditAccessMode records an actual mode switch.
func auditAccessMode(ctx context.Context, session, from, to string) {
	if from == to {
		return
	}
	audit.Emit(ctx, audit.Event{
		Event: "ai.access_mode", Module: "ai", SessionID: session,
		Extra: map[string]any{"from": from, "to": to},
	})
}
