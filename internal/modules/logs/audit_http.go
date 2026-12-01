package logs

// Read-only query surface for the hash-chained audit trail.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/audit"
)

type auditResponse struct {
	audit.Page
	RetentionDays int                 `json:"retention_days"`
	ArchiveDir    string              `json:"archive_dir"`
	Archives      []audit.ArchiveInfo `json:"archives"`
}

func (m *Module) handleAudit(w http.ResponseWriter, r *http.Request) {
	sink := m.auditSink()
	if sink == nil {
		writeLogError(w, &logErr{code: "audit_unavailable", msg: "audit store is not configured"})
		return
	}
	q := audit.Query{
		Event: strings.TrimSpace(r.URL.Query().Get("event")),
		Actor: strings.TrimSpace(r.URL.Query().Get("actor")),
		Page:  positiveInt(r.URL.Query().Get("page"), 1),
		Size:  positiveInt(r.URL.Query().Get("size"), 50),
	}
	var err error
	if q.From, err = parseAuditTime(r.URL.Query().Get("from"), false); err != nil {
		writeLogError(w, &logErr{code: "args_invalid", msg: "from: " + err.Error()})
		return
	}
	if q.To, err = parseAuditTime(r.URL.Query().Get("to"), true); err != nil {
		writeLogError(w, &logErr{code: "args_invalid", msg: "to: " + err.Error()})
		return
	}
	page, err := sink.QueryPage(r.Context(), q)
	if err != nil {
		writeLogError(w, &logErr{code: "internal", msg: err.Error()})
		return
	}
	archives := sink.ArchiveStats()
	if archives == nil {
		archives = []audit.ArchiveInfo{}
	}
	writeJSON(w, http.StatusOK, auditResponse{
		Page: page, RetentionDays: sink.RetentionDays(),
		ArchiveDir: sink.ArchiveDir(), Archives: archives,
	})
}

func positiveInt(raw string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// parseAuditTime accepts RFC3339 or a date. A date used as `to` covers the
// whole day; used as `from` it starts at midnight.
func parseAuditTime(raw string, endOfDay bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		return time.Time{}, err
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Nanosecond)
	}
	return t, nil
}
