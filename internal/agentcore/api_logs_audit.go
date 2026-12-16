package agentcore

// P2c-4: GET /v1/logs/audit reads the agent's own hash chain.
//
// The panel used to answer /api/logs/audit from its own audit_logs table; that
// table stops receiving node events once the agent writes them, so the audit
// page now asks the node. This is a read-only surface: it never writes, never
// verifies and never re-chains a row, and it names no file — the only source is
// state/node.db.
//
// database/sql is deliberately absent (lint-arch rule 10 keeps transport and
// SQL apart): the handle comes from s.db.SQL(), exactly like api_idem.go.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
)

const (
	apiPathLogsAudit = "/v1/logs/audit"

	// auditRetentionDays is the agent's fixed retention window. It is a report
	// field: the endpoint does not prune, and the panel does not drive the
	// agent's retention policy (agent-api §9.7).
	auditRetentionDays = 90
	auditDefaultSize   = 50
	auditMaxSize       = 200

	// auditTSLayout is the fixed-width stamp internal/core/audit writes. SQLite
	// compares ts as text, so a filter bound must be formatted the same way or
	// a row on the boundary would sort on the wrong side of it.
	auditTSLayout = "2006-01-02T15:04:05.000000000Z07:00"
)

// auditQuery is the parsed filter. Zero From/To mean unbounded.
type auditQuery struct {
	from  time.Time
	to    time.Time
	event string
	actor string
	page  int
	size  int
}

// routeLogAudit dispatches GET /v1/logs/audit from the file/log dispatcher's
// default branch. It reports false for every other path so that dispatcher
// keeps its existing 404 behaviour.
func (s *APIServer) routeLogAudit(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path != apiPathLogsAudit {
		return false
	}
	if requireGET(w, r, rid) {
		s.handleLogAudit(w, r, rid)
	}
	return true
}

// handleLogAudit answers GET /v1/logs/audit?from=&to=&event=&actor=&page=&size=.
// A server without the agent database has no chain to read: it answers 503
// audit_unavailable rather than an empty trail that would look like "no events".
func (s *APIServer) handleLogAudit(w http.ResponseWriter, r *http.Request, rid string) {
	if s.db == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "audit_unavailable",
			"the agent audit store is not configured", rid)
		return
	}
	q, ok := parseAuditQuery(w, r, rid)
	if !ok {
		return
	}
	page, err := s.queryAuditPage(r, q)
	if err != nil {
		// The SQL error may name the database file; the client gets a stable
		// code and the detail stays in the agent log.
		s.log.Error("agent api: audit query failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the audit chain", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: page, RequestID: rid,
	})
}

// parseAuditQuery validates the query string. event/actor are exact matches,
// from/to are RFC3339 instants (the page sends toISOString()); page and size
// are forgiving, because a bad page number is a display issue, not a request
// the server should refuse.
func parseAuditQuery(w http.ResponseWriter, r *http.Request, rid string) (auditQuery, bool) {
	values := r.URL.Query()
	q := auditQuery{
		event: strings.TrimSpace(values.Get("event")),
		actor: strings.TrimSpace(values.Get("actor")),
		page:  auditPositiveArg(values.Get("page"), 1),
		size:  auditPositiveArg(values.Get("size"), auditDefaultSize),
	}
	if q.size > auditMaxSize {
		q.size = auditMaxSize
	}
	var err error
	if q.from, err = auditTimeArg(values.Get("from")); err != nil {
		writeAPIFieldError(w, rid, "from", "from must be an RFC3339 timestamp")
		return auditQuery{}, false
	}
	if q.to, err = auditTimeArg(values.Get("to")); err != nil {
		writeAPIFieldError(w, rid, "to", "to must be an RFC3339 timestamp")
		return auditQuery{}, false
	}
	return q, true
}

// auditPositiveArg keeps a positive integer and falls back otherwise. A page of
// 0 would otherwise mean "before the first row" and silently return an empty
// page that looks like the end of the trail.
func auditPositiveArg(raw string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// auditTimeArg parses one optional RFC3339 bound. An empty value means
// unbounded; anything else that does not parse is an argument error rather than
// a silently ignored filter.
func auditTimeArg(raw string) (time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, v)
}

// queryAuditPage runs the count and the page over audit_logs. Both statements
// share one WHERE clause, so total always describes the same filter the page
// was cut from. Ordering is id DESC: the chain is append-only, so the newest
// row is the one an operator opening the page expects first.
func (s *APIServer) queryAuditPage(r *http.Request, q auditQuery) (agentapi.AuditPage, error) {
	ctx := r.Context()
	where, args := auditWhere(q)
	out := agentapi.AuditPage{
		Items: []agentapi.AuditRow{}, Page: q.page, Size: q.size,
		RetentionDays: auditRetentionDays, Archives: []agentapi.AuditArchive{},
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM audit_logs`+where, args...).Scan(&out.Total); err != nil {
		return agentapi.AuditPage{}, err
	}
	args = append(args, q.size, (q.page-1)*q.size)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, ts, actor, event, target, detail_json, prev_hash, hash
		 FROM audit_logs`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return agentapi.AuditPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			row    agentapi.AuditRow
			detail string
		)
		if err := rows.Scan(&row.ID, &row.TS, &row.Actor, &row.Event, &row.Target,
			&detail, &row.PrevHash, &row.Hash); err != nil {
			return agentapi.AuditPage{}, err
		}
		row.Detail = auditDetailJSON(detail)
		out.Items = append(out.Items, row)
	}
	return out, rows.Err()
}

// auditWhere builds the shared filter. The ts bounds are formatted exactly as
// the audit writer stores them, so the text comparison stays a range rather
// than a prefix match.
func auditWhere(q auditQuery) (string, []any) {
	var clauses []string
	var args []any
	if !q.from.IsZero() {
		clauses = append(clauses, "ts >= ?")
		args = append(args, q.from.UTC().Format(auditTSLayout))
	}
	if !q.to.IsZero() {
		clauses = append(clauses, "ts <= ?")
		args = append(args, q.to.UTC().Format(auditTSLayout))
	}
	if q.event != "" {
		clauses = append(clauses, "event = ?")
		args = append(args, q.event)
	}
	if q.actor != "" {
		clauses = append(clauses, "actor = ?")
		args = append(args, q.actor)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// auditDetailJSON passes the stored detail through untouched. A row whose
// detail_json is not valid JSON still renders: the page gets an empty object
// instead of a response that fails to decode.
func auditDetailJSON(raw string) json.RawMessage {
	if json.Valid([]byte(raw)) {
		return json.RawMessage(raw)
	}
	return json.RawMessage("{}")
}
