// Package invoke is the single execution entry for tool calls: the browser,
// the node API and the AI all go through it (01 §4.1).
//
// M0-1 defines the envelope only. Routing, allowlist checks, approval, snapshot
// and audit (pipeline order in 01 §7.4) land in M0-2 — the order is not
// negotiable and the allowlist check must happen before approval.
package invoke

// Envelope is the uniform response for every tool call.
type Envelope struct {
	OK        bool   `json:"ok"`
	Data      any    `json:"data,omitempty"`
	Error     *Error `json:"error,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

// Error carries a stable machine code plus a human message.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes (01 §4.6). Only the ones M0 can produce are listed; the rest are
// added with the features that emit them.
const (
	CodeUnauthenticated  = "unauthenticated"
	CodePermissionDenied = "permission_denied"
	CodeToolNotFound     = "tool_not_found"
	CodeArgsInvalid      = "args_invalid"
	CodeModuleDisabled   = "module_disabled"
	CodeInternal         = "internal"
)

// Fail builds an error envelope with zero elapsed time.
func Fail(code, message string) Envelope {
	return Envelope{OK: false, Error: &Error{Code: code, Message: message}}
}
