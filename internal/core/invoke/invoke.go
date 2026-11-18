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
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/core/registry"
)

// Error codes, verbatim from 01 §4.6. Clients branch on the code, never on the
// message, which is human-facing and may be localised.
const (
	CodeUnauthenticated  = "unauthenticated"
	CodePermissionDenied = "permission_denied"
	CodeNodeOffline      = "node_offline"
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
	Tool      string          `json:"tool"`
	Args      json.RawMessage `json:"args,omitempty"`
	RequestID string          `json:"-"`
}

// Dispatcher routes invoke requests to registered tools.
type Dispatcher struct {
	reg *registry.Registry
	log *slog.Logger
}

// NewDispatcher wires a registry into the invoke entry point.
func NewDispatcher(reg *registry.Registry, log *slog.Logger) *Dispatcher {
	if log == nil {
		log = slog.Default()
	}
	return &Dispatcher{reg: reg, log: log}
}

// Invoke executes one tool call and returns the envelope plus the HTTP status
// that matches its error code.
func (d *Dispatcher) Invoke(ctx context.Context, req Request) (Envelope, int) {
	start := time.Now()
	env := Envelope{Meta: Meta{Tool: req.Tool, RequestID: req.RequestID}}

	fail := func(code, msg string) (Envelope, int) {
		env.OK = false
		env.Error = &Error{Code: code, Msg: msg}
		env.Meta.ElapsedMS = time.Since(start).Milliseconds()
		return env, StatusFor(code)
	}

	if strings.TrimSpace(req.Tool) == "" {
		return fail(CodeArgsInvalid, "tool is required")
	}

	module, t, ok := d.reg.FindTool(req.Tool)
	if !ok {
		return fail(CodeToolNotFound, "unknown tool: "+req.Tool)
	}
	env.Meta.Module = module
	if d.reg.IsDisabled(module) {
		// A disabled module's tools disappear with it: otherwise the AI could
		// still drive a feature the operator switched off.
		return fail(CodePermissionDenied, "module "+module+" is disabled")
	}

	if t.Validate != nil {
		if err := t.Validate(req.Args); err != nil {
			return fail(CodeArgsInvalid, err.Error())
		}
	}

	// Build-only tools execute on the node. Until the agent link exists
	// (M0-3) they must fail loudly rather than pretend to run on the panel.
	if t.Call == nil {
		return fail(CodeNodeOffline, "tool "+req.Tool+" runs on the node; agent link lands in M0-3")
	}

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
		}
		d.log.Warn("tool failed", "tool", req.Tool, "module", module, "code", code, "err", err)
		return fail(code, err.Error())
	}

	env.OK = true
	env.Data = data
	env.Meta.ElapsedMS = time.Since(start).Milliseconds()
	return env, StatusFor("")
}

// StatusFor maps an error code to the HTTP status listed in 01 §4.6.
func StatusFor(code string) int {
	switch code {
	case "":
		return 200
	case CodeUnauthenticated:
		return 401
	case CodePermissionDenied:
		return 403
	case CodeToolNotFound:
		return 404
	case CodeArgsInvalid:
		return 422
	case CodeApprovalRequired:
		return 202
	case CodeApprovalExpired, CodeAppNotCompatible, CodeJobConflict:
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
