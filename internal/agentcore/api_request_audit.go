package agentcore

// P4a request-level write audit: one "api.write" row per successful write
// request, independent of the handler-level action rows of api_audit.go.
//
// The two layers answer different questions and are deliberately not
// deduplicated:
//
//   - an action row (emitActionAudit) says what changed: "system.service.start"
//     on "nginx.service". Only a handler that was instrumented emits one, and the
//     P4b/c/d surfaces are still adding them;
//   - a request row says that a write was accepted at all, with the method, the
//     status, the request id and the jti of the approval token it spent. Every
//     write route gets one, so a mutation that reaches a handler nobody
//     instrumented still leaves a trace, and the row still links back to
//     approval_consumed.
//
// The row is safe to keep forever: it carries the path and never the body or
// the query string, because a DSN, a password or a token travels in one of
// those and the audit trail is not a place to remember a secret.
//
// A WebSocket upgrade is a session, not a write: /v1/terminal is answered by
// the pre-bearer branch in ServeHTTP, which returns before this wrapper is
// installed. The status check below keeps a 101 from ever becoming a write row
// if a future route hijacks through the wrapper.

import (
	"net/http"
	"strings"

	"saopanel/internal/core/audit"
)

const (
	// apiAuditWriteEvent names the request row. A trail filter uses it to
	// separate "a write happened" from "this is what changed".
	apiAuditWriteEvent = "api.write"
	// apiAuditWriteToolPrefix makes the row's tool the verb that carried the
	// write ("api.post"), so the method survives even when Extra is projected
	// away.
	apiAuditWriteToolPrefix = "api."
)

// apiStatusRecorder records the status of the response that actually went out.
// Write routes answer through writeAPIJSON, which calls WriteHeader, or with a
// direct 204; the Write path covers a handler that only writes a body, and the
// implicit 200 is what the client received.
type apiStatusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func newAPIStatusRecorder(w http.ResponseWriter) *apiStatusRecorder {
	return &apiStatusRecorder{ResponseWriter: w}
}

// WriteHeader keeps the first status: a second call is a handler bug, but the
// row must report the status the client saw, not the discarded retry.
func (w *apiStatusRecorder) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *apiStatusRecorder) Write(p []byte) (int, error) {
	if !w.wrote {
		w.status, w.wrote = http.StatusOK, true
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection so an upload chunk
// or a long commit can extend its read/write deadline through this recorder.
func (w *apiStatusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Status is the status the client received. A handler that returned without
// writing anything produced the implicit 200 net/http sends, not a zero.
func (w *apiStatusRecorder) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// routeAudited is ServeHTTP's tail: it routes the request and then records the
// request-level write row. It lives here rather than inline because
// api_server.go already spends its whole 400-line architecture budget.
func (s *APIServer) routeAudited(w http.ResponseWriter, r *http.Request, rid string) {
	// Only a write method needs its status tracked: a read route may stream or
	// hijack (GET /v1/logs/tail/stream), and the wrapper must not stand between
	// those handlers and the connection.
	if !isAPIWriteMethod(r.Method) {
		s.route(w, r, rid)
		return
	}
	// The jti header is agent-internal. Dropping whatever arrived in it before
	// the route runs is what makes the column trustworthy: consume (api_approval.go)
	// sets it again only after it committed the token, so a caller cannot name a
	// jti in the chain row of a write it never approved.
	r.Header.Del(apiApprovalJTIHeader)
	rec := newAPIStatusRecorder(w)
	s.route(rec, r, rid)
	status := rec.Status()
	if !apiRequestAudited(r.Method, r.URL.Path, status) {
		return
	}
	s.emitRequestAudit(r, rid, status)
}

// emitRequestAudit writes the request row. It is not emitActionAudit
// (api_audit.go): that helper carries no approval_jti/request_id, and those two
// columns are exactly what this row exists to fill. The principal rule is the
// same one — identity sub, fallback principal — and the fallback constants are
// shared, so the action row and the request row of one call never name
// different principals.
//
// request_id is a field, not an Extra key: NodeSink stores it in its own column
// and detail_json must not repeat it. approval_jti stays empty for a write that
// needed no approval, which is the truth and not a missing value.
func (s *APIServer) emitRequestAudit(r *http.Request, rid string, status int) {
	actor, clientID := apiAuditActorLocal, apiAuditClientLocal
	if id, ok := APIIdentityFromContext(r.Context()); ok {
		if sub := strings.TrimSpace(id.Sub); sub != "" {
			actor = sub
		}
		if cid := strings.TrimSpace(id.ClientID); cid != "" {
			clientID = cid
		}
	}
	audit.Emit(r.Context(), audit.Event{
		Event:       apiAuditWriteEvent,
		Tool:        apiAuditWriteToolPrefix + strings.ToLower(r.Method),
		Path:        r.URL.Path,
		Actor:       actor,
		ApprovalJTI: strings.TrimSpace(r.Header.Get(apiApprovalJTIHeader)),
		RequestID:   rid,
		Extra: map[string]any{
			"method":    r.Method,
			"status":    status,
			"client_id": clientID,
		},
	})
}

// isAPIWriteMethod reports whether the method mutates state. GET, HEAD and
// OPTIONS are reads: a query string that names an action does not make one.
func isAPIWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// apiRequestAudited is the rule for the request row: a write method, a status
// that says the write was accepted (2xx) or redirected (3xx), and not the
// WebSocket route. A 4xx is a refusal and a 5xx a failure — in both the
// mutation did not happen or the client was told it did not — so neither may
// announce a successful write.
func apiRequestAudited(method, path string, status int) bool {
	if !isAPIWriteMethod(method) {
		return false
	}
	if path == apiPathTerminalWS {
		// The upgrade is a session, not a write. POST /v1/terminal/tickets is a
		// separate path and keeps its own request row.
		return false
	}
	if isUploadChunkPath(path) {
		// A GB upload is hundreds of chunks. The session's complete row is the
		// mutation worth recording; one row per 8 MiB would bury the chain
		// without telling an operator anything the complete row does not.
		return false
	}
	if status < http.StatusOK || status >= http.StatusBadRequest {
		return false
	}
	// 101 is in the 2xx class by RFC but means "the connection changed
	// protocol": it must never be recorded as a mutation.
	return status != http.StatusSwitchingProtocols
}
