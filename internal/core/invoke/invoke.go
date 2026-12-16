// Package invoke is the single execution entry for tool calls: the browser,
// the node API and the AI all go through it (01 §4.1).
//
// M0-2 covers the first three pipeline steps (registry → scope → schema) and
// the uniform envelope. Allowlist, approval, snapshot, verify and rollback are
// added in M1 along with the write tools that need them — but the envelope and
// error codes are fixed now so clients never have to change.
package invoke

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// Error codes, verbatim from 01 §4.6. Clients branch on the code, never on the
// message, which is human-facing and may be localised.
const (
	CodeUnauthenticated  = "unauthenticated"
	CodePermissionDenied = "permission_denied"
	CodeNodeOffline      = "node_offline"
	CodeNodeNotFound     = protocol.CodeNodeNotFound
	CodeNodeRequired     = "node_required"
	CodeToolNotFound     = "tool_not_found"
	CodeArgsInvalid      = "args_invalid"
	CodeApprovalRequired = "approval_required"
	CodeApprovalExpired  = "approval_expired"
	CodeTimeout          = "timeout"
	CodeAppNotCompatible = "app_not_compatible"
	CodeJobConflict      = "job_conflict"
	CodeRateLimited      = "rate_limited"
	CodeInternal         = "internal"
)

// defaultTimeout bounds a tool call when the tool does not declare one.
const defaultTimeout = 30 * time.Second

// Envelope is the single response shape for every tool call (01 §4.1):
// {ok, data, error:{code,msg}, meta}. data and error are always present so
// clients need no presence checks.
type Envelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data"`
	Error *Error `json:"error"`
	Meta  Meta   `json:"meta"`
}

// Error carries a stable code plus a human-readable message.
type Error struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

// Meta is non-authoritative call context: what ran, where, how long, and the
// request id that ties the call to the audit trail.
type Meta struct {
	Tool      string `json:"tool,omitempty"`
	Module    string `json:"module,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

// Request is the invoke body. request_id is filled in by the transport, never
// by the client.
type Request struct {
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args,omitempty"`
	Approval string          `json:"approval,omitempty"`
	Actor    string          `json:"-"`
	Role     string          `json:"-"`
	// AllowRoots replaces the owning module's declared roots for this call.
	// It is internal only (json:"-"): the AI loop sets it to ["/"] in full
	// access mode so the agent-side policy remains the final boundary.
	AllowRoots []string `json:"-"`
	// APIKey marks a script principal. It is set by the transport, never by a
	// client body, and only tightens the risk gate.
	APIKey    bool     `json:"-"`
	Scopes    []string `json:"-"`
	RequestID string   `json:"-"`
}

// Approver is the approval gate. Consume validates the nonce and burns it.
type Approver interface {
	Consume(ctx context.Context, nonce, tool, argsHash string) (approval.Approval, error)
}

// Dispatcher routes invoke requests to registered tools.
type Dispatcher struct {
	reg   *registry.Registry
	log   *slog.Logger
	appr  Approver
	roots RootExpander
}

// NewDispatcher wires a registry into the invoke entry point. roots enforces
// each module's declared roots (roots.go); nil is accepted so `module list` and
// tests can build a dispatcher without a policy, and a tool whose module
// declares roots then fails closed.
func NewDispatcher(reg *registry.Registry, log *slog.Logger, appr Approver, roots RootExpander) *Dispatcher {
	if log == nil {
		log = slog.Default()
	}
	return &Dispatcher{reg: reg, log: log, appr: appr, roots: roots}
}

// Invoke executes one tool call and returns the envelope plus the HTTP status
// that matches its error code.
func (d *Dispatcher) Invoke(ctx context.Context, req Request) (Envelope, int) {
	start := time.Now()
	env := Envelope{Meta: Meta{Tool: req.Tool, RequestID: req.RequestID}}

	module, t, code, msg := d.prepare(req)
	if code != "" {
		return env.fail(code, msg, start)
	}
	env.Meta.Module = module

	ctx, code, msg = d.gate(ctx, req, module, t)
	if code != "" {
		return env.fail(code, msg, start)
	}

	data, code, msg := d.run(ctx, req, t, module)
	if code != "" {
		return env.fail(code, msg, start)
	}
	env.OK = true
	env.Data = data
	env.Meta.ElapsedMS = time.Since(start).Milliseconds()
	return env, StatusFor("")
}

// prepare runs the cheap gates: tool exists, module is enabled, arguments are
// valid, and the tool actually has a caller. It returns an empty code on
// success; the caller turns the code into an envelope.
func (d *Dispatcher) prepare(req Request) (string, tool.Tool, string, string) {
	if strings.TrimSpace(req.Tool) == "" {
		return "", tool.Tool{}, CodeArgsInvalid, "tool is required"
	}
	module, t, ok := d.reg.FindTool(req.Tool)
	if !ok {
		return "", tool.Tool{}, CodeToolNotFound, "unknown tool: " + req.Tool
	}
	// A disabled module's tools disappear with it: otherwise the AI could still
	// drive a feature the operator switched off.
	if d.reg.IsDisabled(module) {
		return module, t, CodePermissionDenied, "module " + module + " is disabled"
	}
	if t.Validate != nil {
		if err := t.Validate(req.Args); err != nil {
			return module, t, CodeArgsInvalid, err.Error()
		}
	}
	// Every path argument must stay inside what the module declared. This runs
	// before approval: a call the panel would refuse should never reach a
	// human, or approvals become a reflex (01 §7.4).
	if code, msg := d.checkToolRoots(module, t, req); code != "" {
		return module, t, code, msg
	}
	// Build-only tools execute on the node. Until the agent link exists (M0-3)
	// they must fail loudly rather than pretend to run on the panel.
	if t.Call == nil {
		return module, t, CodeNodeOffline, "tool " + req.Tool + " runs on the node; agent link lands in M0-3"
	}
	return module, t, "", ""
}

// gate enforces the approval requirement for write-risk tools. The nonce is
// bound to the tool and a hash of the arguments, so an approval for one payload
// cannot be replayed for another.
func (d *Dispatcher) gate(ctx context.Context, req Request, module string, t tool.Tool) (context.Context, string, string) {
	// A transport may authenticate once and carry the principal in context
	// (MCP does). Explicit request fields win, but an empty field must not
	// silently erase an already-authenticated role or key scope.
	req = requestPrincipal(ctx, req)
	ctx = approval.WithPrincipal(ctx, approval.Principal{
		Actor: req.Actor, Role: req.Role, APIKey: req.APIKey, Scopes: req.Scopes,
	})
	// CanTool carries the module gate: the root surfaces (files.*, site.*)
	// answer 403 to every browser role, while the risk class alone would let a
	// viewer read or an operator write them through the agent's FullRoot.
	if !auth.CanTool(req.Role, module, t.Risk) {
		return ctx, CodePermissionDenied,
			"role " + roleLabel(req.Role) + " may not run " + t.Risk.String() +
				" tools in module " + module
	}
	// API keys are stricter than their role: even an admin key must opt in to
	// destructive tools explicitly at creation time (01 §4.7).
	if req.APIKey && t.Risk == tool.RiskDestructive && !auth.AllowsDestructive(req.Scopes) {
		return ctx, CodePermissionDenied, "this api key may not run destructive tools"
	}
	if !t.Risk.NeedsApproval() {
		return ctx, "", ""
	}
	if d.appr == nil {
		return ctx, CodeApprovalRequired, "this call needs an approval, but approvals are not wired"
	}
	a, err := d.appr.Consume(ctx, req.Approval, req.Tool, approval.HashArgs(req.Tool, req.Args))
	if err != nil {
		code := CodeApprovalRequired
		var coded interface{ Code() string }
		if errors.As(err, &coded) {
			code = coded.Code()
		}
		return ctx, code, err.Error()
	}
	return approval.WithID(ctx, a.ID), "", ""
}

// requestPrincipal fills the authorization fields from the context principal
// when the caller did not set them. The direction is deliberately one-way:
// context can tighten or supply a credential, but a request body never sets
// these fields (Request marks them json:"-").
func requestPrincipal(ctx context.Context, req Request) Request {
	p, ok := approval.PrincipalFrom(ctx)
	if !ok {
		return req
	}
	if req.Actor == "" {
		req.Actor = p.Actor
	}
	if req.Role == "" {
		req.Role = p.Role
	}
	if !req.APIKey {
		req.APIKey = p.APIKey
	}
	if len(req.Scopes) == 0 {
		req.Scopes = p.Scopes
	}
	return req
}

func roleLabel(role string) string {
	if role == "" {
		return "internal"
	}
	return role
}

// run applies the timeout and maps a tool error to its envelope code.
func (d *Dispatcher) run(ctx context.Context, req Request, t tool.Tool, module string) (any, string, string) {
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	data, err := t.Call(callCtx, req.Args)
	if err != nil {
		code := CodeInternal
		var coded interface{ Code() string }
		switch {
		case errors.As(err, &coded):
			code = coded.Code()
		case errors.Is(err, context.DeadlineExceeded):
			code = CodeTimeout
		case errors.Is(err, fs.ErrPermission):
			// A tool that hits EACCES/EPERM (file.* on a root-owned path,
			// an unreadable secret) must surface as 403, not 500.
			code = CodePermissionDenied
		}
		d.log.Warn("tool failed", "tool", req.Tool, "module", module, "code", code, "err", err)
		return nil, code, err.Error()
	}
	return data, "", ""
}

// fail fills the envelope's error half and computes the elapsed time once.
func (e *Envelope) fail(code, msg string, start time.Time) (Envelope, int) {
	e.OK = false
	e.Error = &Error{Code: code, Msg: msg}
	e.Meta.ElapsedMS = time.Since(start).Milliseconds()
	return *e, StatusFor(code)
}

// StatusFor maps an error code to the HTTP status listed in 01 §4.6.
func StatusFor(code string) int {
	switch code {
	case "":
		return 200
	case CodeUnauthenticated:
		return 401
	case CodePermissionDenied, CodeOutsideToolRoots:
		return 403
	case CodeToolNotFound:
		return 404
	case CodeNodeNotFound:
		return 404
	case CodeArgsInvalid:
		return 422
	case CodeApprovalRequired:
		// 403: an unapproved write is a rejection, not "accepted and waiting".
		// A created approval is its own resource and answers 201.
		return 403
	case CodeApprovalExpired, CodeAppNotCompatible, CodeJobConflict:
		return 409
	case CodeNodeRequired:
		// 409: no node was chosen and this panel has no home, so the request
		// conflicts with the panel's state rather than failing inside the tool.
		return 409
	case CodeNodeOffline:
		return 503
	case CodeTimeout:
		return 504
	case CodeRateLimited:
		return 429
	default:
		return 500
	}
}
