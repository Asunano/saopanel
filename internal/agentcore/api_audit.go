package agentcore

// P4a action audit: one row per successful action of the new write surfaces.
//
// The P4a modules (system, redis, docker, security) share this
// helper instead of copying an audit.Event literal into every handler. Two
// rules hold at every call site:
//
//   - only a successful action is written. A rejected or failed action must
//     not announce an outcome that never happened, so the call sits after the
//     backend returned and before the envelope goes out;
//   - the event names the domain, the tool names the approval tool and the path
//     names the one resource. Tokens, secrets and argv are never arguments
//     here: audit.Emit redacts secret-looking Extra keys anyway, but a call
//     site must not rely on that.
//
// The row carries the same two columns as the request row of api_request_audit.go,
// read from the request's own headers rather than from a handler-local string:
// approval_jti links the action to the approval_consumed record it spent, and
// request_id links it to the panel trace and to the api.write row of the same
// request. Both are fields of audit.Event — Extra must not repeat request_id.

import (
	"net/http"
	"strings"

	"saopanel/internal/core/audit"
)

// The principal fallbacks. A write request is authenticated before it reaches
// these handlers, so they only apply to a context that lost its identity —
// the row still says who could have done it instead of an empty actor.
const (
	apiAuditActorLocal  = "local-admin"
	apiAuditClientLocal = "local"
)

// emitActionAudit writes the one row for a successful action. actor is the
// identity's sub and client_id goes to Extra, matching the audit row fields of
// the design: the hash chain records the principal and the client separately.
//
// It takes the request because the two link columns live on it: consume sets
// apiApprovalJTIHeader only after it committed the token, and the panel's
// X-Request-Id arrives with the call. A request that spent no approval leaves
// the jti empty, which is the truth; the request id is empty when the client
// sent none or sent one that isAPIRequestID would not accept.
//
// extra carries event-specific leftovers and is copied; a caller's map is
// never modified and may be nil. A request_id key is dropped: the column owns
// that value.
func (s *APIServer) emitActionAudit(r *http.Request, event, tool, target string, extra map[string]any) {
	ctx := r.Context()
	actor, clientID := apiAuditActorLocal, apiAuditClientLocal
	if id, ok := APIIdentityFromContext(ctx); ok {
		if sub := strings.TrimSpace(id.Sub); sub != "" {
			actor = sub
		}
		if cid := strings.TrimSpace(id.ClientID); cid != "" {
			clientID = cid
		}
	}
	out := make(map[string]any, len(extra)+1)
	for k, v := range extra {
		if k == "request_id" {
			continue
		}
		out[k] = v
	}
	out["client_id"] = clientID
	audit.Emit(ctx, audit.Event{
		Event:       event,
		Tool:        tool,
		Path:        target,
		Actor:       actor,
		ApprovalJTI: strings.TrimSpace(r.Header.Get(apiApprovalJTIHeader)),
		RequestID:   apiAuditRequestID(r),
		Extra:       out,
	})
}

// apiAuditRequestID is the request id the row may claim. The id is minted in
// ServeHTTP when the client sent none, and that value is not on the request;
// an action row then stays empty instead of inventing a second id that the
// client never saw. A client-supplied value is kept only when it passes the
// same rule the request row applies, so the two rows of one request cannot
// disagree about a malformed id.
func apiAuditRequestID(r *http.Request) string {
	rid := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	if !isAPIRequestID(rid) {
		return ""
	}
	return rid
}
