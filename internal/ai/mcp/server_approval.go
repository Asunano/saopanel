package mcp

// The approval gate: who may run what, and the approval an external client
// has to redeem before a write runs.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/pkg/tool"
)

// execute resolves an approved nonce and runs the call through the shared
// dispatcher. It is separate from call so both stay inside the function-length
// budget and the authorization steps above read top to bottom.
func (s *Server) execute(ctx context.Context, p toolCallParams, args json.RawMessage,
	principal approval.Principal, resp rpcResponse) (int, rpcResponse) {
	approvalToken, requested, early := s.resolveApproval(ctx, p.Approval, principal, resp)
	if early != nil {
		return early.status, early.resp
	}
	if s.Dispatcher == nil {
		resp.Error = &rpcError{Code: -32603, Message: "invoke dispatcher is not wired"}
		return http.StatusOK, resp
	}
	env, status := s.Dispatcher.Invoke(ctx, invoke.Request{
		Tool: p.Name, Args: args, Approval: approvalToken,
		Actor: principal.Actor, Role: principal.Role,
		APIKey: principal.APIKey, Scopes: principal.Scopes,
	})
	s.auditConsumed(ctx, requested, principal, env)
	if env.OK {
		resp.Result = successResult(env.Data)
		return http.StatusOK, resp
	}
	if env.Error != nil && status == http.StatusForbidden &&
		env.Error.Code == invoke.CodePermissionDenied {
		resp.Result = permissionResult(env.Error.Code, env.Error.Msg)
		return status, resp
	}
	msg := "tool invocation failed"
	if env.Error != nil {
		msg = env.Error.Code + ": " + env.Error.Msg
	}
	resp.Result = errorResult(msg)
	if env.Error != nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		resp.Result = map[string]any{"isError": true, "code": env.Error.Code}
	}
	return http.StatusOK, resp
}

// auditConsumed records who spent an approval nonce. Consume runs inside the
// shared dispatcher, which knows the tool and the args hash but not this
// transport's principal, so the actor is added here instead of widening the
// shared approval type. The row is re-read because the dispatcher burns the
// nonce only after its own gates pass: a call refused for its arguments leaves
// the approval approved, and one the dispatcher refuses as approval_* was never
// burned, so neither is a consumption.
func (s *Server) auditConsumed(ctx context.Context, a *approval.Approval,
	principal approval.Principal, env invoke.Envelope) {
	if a == nil || s.Approvals == nil {
		return
	}
	if env.Error != nil && (env.Error.Code == invoke.CodeApprovalRequired ||
		env.Error.Code == invoke.CodeApprovalExpired) {
		return
	}
	cur, err := s.Approvals.Get(ctx, a.ID)
	if err != nil || cur.Status != approval.Used {
		return
	}
	audit.Emit(ctx, audit.Event{
		Event: "mcp.approval.consumed", Actor: principal.Actor,
		ApprovalID: a.ID, Tool: a.Tool,
		Extra: map[string]any{"requested_by": a.Actor},
	})
}

// toolEnabled reports whether the current catalogue still offers name. A nil
// Tools skips the check (a bare Server used by transport tests); production
// always wires visibleTools, so a disabled skill is refused before an approval
// is minted or a tool runs.
func (s *Server) toolEnabled(name string) (bool, error) {
	if s.Tools == nil {
		return true, nil
	}
	list, err := s.Tools()
	if err != nil {
		return false, err
	}
	for _, t := range list {
		if t.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// principalFrom reads the authenticated caller carried by the transport. A
// caller that only set the legacy role key (module tests) still gets a
// principal; the empty role is the trusted in-process policy, never an
// anonymous HTTP request because the transport rejects that earlier.
//
// The actor stays empty when the caller is unknown. It used to fall back to
// the shared name "mcp", which made an approval look like it belonged to
// everybody: D1 binds an approval to the principal that asked for it, and a
// shared name binds it to nobody (F-06). A write that needs approval is
// refused instead of being minted for a nameless actor.
func principalFrom(ctx context.Context) approval.Principal {
	p, ok := approval.PrincipalFrom(ctx)
	if !ok {
		p = approval.Principal{Role: approval.RoleFrom(ctx)}
	}
	return p
}

// deny applies the role and API-key scope policy before an approval is
// created. A call this principal can never execute must not become a human
// approval request.
func deny(p approval.Principal, module string, t tool.Tool) (string, string) {
	if !auth.CanTool(p.Role, module, t.Risk) {
		return invoke.CodePermissionDenied,
			"this principal may not run " + t.Risk.String() + " tools in module " + module
	}
	// The same rule as the module HTTP gate (internal/api/router.go): a key
	// without the destructive scope never writes, not even with an approval.
	// /mcp is a script surface, so it must not be looser than the browser
	// proxy for the same key.
	if p.APIKey && t.Risk >= tool.RiskWrite && !auth.AllowsDestructive(p.Scopes) {
		return invoke.CodePermissionDenied,
			"this api key may not run write tools without the destructive scope"
	}
	return "", ""
}

type earlyResponse struct {
	status int
	resp   rpcResponse
}

// resolveApproval accepts either the nonce (the internal bearer) or the public
// approval id. An external MCP client sees only the id in the 202 response, so
// requiring it to fetch a nonce from a separate API would make the flow
// unusable. An id is translated to its nonce only when the row is approved and
// the caller is the principal that asked for it: an approval is one person's
// consent to one call, never a coupon anyone holding the id can spend.
func (s *Server) resolveApproval(ctx context.Context, raw string, principal approval.Principal,
	resp rpcResponse) (string, *approval.Approval, *earlyResponse) {
	token := strings.TrimSpace(raw)
	if token == "" || s.Approvals == nil {
		return token, nil, nil
	}
	a, err := s.Approvals.Get(ctx, token)
	if err != nil {
		// Not an approval id. A 32-hex token is the shape of a nonce: accepting
		// it would let anyone who ever saw a nonce (a log line, a screenshot,
		// an old response) spend the approval directly, which is what the id →
		// nonce indirection exists to prevent. Refuse it here, before the
		// dispatcher can classify it as a nonce.
		if isNonceShape(token) {
			resp.Result = permissionResult(codeApprovalNonceNotAccepted,
				"mcp does not accept an approval nonce; pass the approval_id returned by this endpoint")
			return "", nil, &earlyResponse{status: http.StatusForbidden, resp: resp}
		}
		return token, nil, nil // not an id; let invoke classify it
	}
	// Actor is the audit name, and for a script key it is `key:<name>`, so the
	// equality also pins the key that minted the approval. A row without an
	// actor cannot be matched to anyone, so it fails closed.
	if a.Actor == "" || a.Actor != principal.Actor {
		resp.Result = permissionResult(codeApprovalForbidden,
			"approval "+a.ID+" was requested by another principal")
		return "", nil, &earlyResponse{status: http.StatusForbidden, resp: resp}
	}
	switch a.Status {
	case approval.Approved:
		return a.Nonce, &a, nil
	case approval.Pending:
		resp.Result = map[string]any{
			"approval_required": true, "approval_id": a.ID, "status": "pending",
			"message": "管理员尚未批准；批准后用 approval_id 重试。",
		}
		return "", nil, &earlyResponse{status: http.StatusAccepted, resp: resp}
	default:
		resp.Result = errorResult("approval is " + string(a.Status))
		return "", nil, &earlyResponse{status: http.StatusOK, resp: resp}
	}
}

// codeApprovalNonceNotAccepted refuses a raw nonce presented as the approval
// field. The nonce is a bearer secret for the internal dispatcher; this
// transport only redeems the public approval id.
const codeApprovalNonceNotAccepted = "approval_nonce_not_accepted"

// isNonceShape reports whether token has the shape approval randomID mints for
// a nonce: exactly 32 lowercase hex characters. Approval ids are shorter
// ("a" + 12 bytes) and ids of other prefixes are longer, so the shape alone
// identifies a token that must never be redeemed through this transport.
func isNonceShape(token string) bool {
	if len(token) != 32 {
		return false
	}
	for _, r := range token {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (s *Server) ask(ctx context.Context, p toolCallParams, principal approval.Principal, risk string,
	resp rpcResponse) (int, rpcResponse) {
	if s.Approvals == nil {
		resp.Error = &rpcError{Code: -32603, Message: "approval service is not wired"}
		return http.StatusOK, resp
	}
	args := p.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	a, err := s.Approvals.Create(ctx, approval.Request{
		Tool: p.Name, ArgsHash: approval.HashArgs(p.Name, args), Risk: risk,
		Actor: principal.Actor, Reason: "MCP external client requested a write",
	})
	if err != nil {
		resp.Error = &rpcError{Code: -32603, Message: err.Error()}
		return http.StatusOK, resp
	}
	resp.Result = map[string]any{
		"approval_required": true,
		"approval_id":       a.ID,
		"tool":              p.Name,
		"risk":              a.Risk,
		"expires_at":        a.ExpiresAt,
		"message":           "请管理员在面板批准；然后用同一参数，把 approval_id 填入 approval 字段重试。",
	}
	return http.StatusAccepted, resp
}
