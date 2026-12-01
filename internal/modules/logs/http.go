package logs

// HTTP surface: the tail SSE stream plus the read-only JSON endpoints.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"saopanel/internal/core/approval"
)

// heartbeat keeps proxies from closing an idle stream (same 15s as api/sse).
const heartbeat = 15 * time.Second

func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sources", m.handleSources)
	mux.HandleFunc("GET /tail", m.handleTail)
	mux.HandleFunc("GET /query", m.handleQuery)
	mux.HandleFunc("GET /errors", m.handleErrors)
	mux.HandleFunc("GET /summary", m.handleSummary)
	mux.HandleFunc("GET /lifecycle", m.handleLifecycleGet)
	mux.HandleFunc("PUT /lifecycle", m.handleLifecyclePut)
	mux.HandleFunc("POST /lifecycle/run", m.handleLifecycleRun)
	mux.HandleFunc("GET /audit", m.handleAudit)
	mux.HandleFunc("GET /panel-backups", m.handlePanelBackups)
	mux.HandleFunc("POST /panel-backups/run", m.handlePanelBackupRun)
	mux.HandleFunc("GET /panel-backups/download", m.handlePanelBackupDownload)
	return adminOnly(mux)
}

// adminOnly keeps the whole log surface administrator-only. Request paths,
// client addresses and stack traces are operational data: a signed-in
// non-admin must not read them through a module handler that sits behind
// requireAuth but not behind requireAdmin.
func adminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if approval.RoleFrom(r.Context()) != "admin" {
			writeLogError(w, &logErr{code: "logs_admin_required", msg: "administrator role required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Module) handleSources(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sources": m.Sources()})
}

func (m *Module) handleQuery(w http.ResponseWriter, r *http.Request) {
	src, _, err := m.pick(r)
	if err != nil {
		writeLogError(w, err)
		return
	}
	lines, err := m.query(r, src)
	if err != nil {
		writeLogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src.ID, "lines": lines, "count": len(lines)})
}

func (m *Module) handleErrors(w http.ResponseWriter, r *http.Request) {
	src, _, err := m.pick(r)
	if err != nil {
		writeLogError(w, err)
		return
	}
	lines, err := m.query(r, src)
	if err != nil {
		writeLogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src.ID, "buckets": aggregate(errorLines(lines), 20)})
}

func (m *Module) handleSummary(w http.ResponseWriter, r *http.Request) {
	src, _, err := m.pick(r)
	if err != nil {
		writeLogError(w, err)
		return
	}
	window, _ := strconv.ParseInt(r.URL.Query().Get("window"), 10, 64)
	summary, err := summarizeSource(src, window)
	if err != nil {
		// Keep the module's own code (not_file, not_access_log) so the
		// transport can answer 422; wrap only a raw os error as read_failed.
		if _, ok := err.(*logErr); !ok {
			err = &logErr{code: "read_failed", msg: err.Error()}
		}
		writeLogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// streamer owns the SSE framing: one write deadline per frame, one flush.
type streamer struct {
	w  http.ResponseWriter
	f  http.Flusher
	rc *http.ResponseController
}

func (s *streamer) send(lines []string, next int64) bool {
	if len(lines) == 0 {
		return true
	}
	body, _ := json.Marshal(map[string]any{"offset": next, "lines": lines})
	_ = s.rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(s.w, "event: lines\ndata: %s\n\n", body); err != nil {
		return false
	}
	s.f.Flush()
	return true
}

func (s *streamer) ping() bool {
	_ = s.rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprint(s.w, ": ping\n\n"); err != nil {
		return false
	}
	s.f.Flush()
	return true
}

// handleTail streams new lines. offset=0 means "start at the end": the first
// event carries the last 200 lines and the offset they end at, so a reconnect
// with that offset resumes without duplicates.
func (m *Module) handleTail(w http.ResponseWriter, r *http.Request) {
	src, offset, err := m.pick(r)
	if err != nil {
		writeLogError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeLogError(w, &logErr{code: "internal", msg: "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	// Flush the headers before the first tick. A resume at EOF has no line to
	// send yet; without this flush the browser's EventSource stays in
	// "connecting" until the 15s heartbeat and the page looks stuck.
	flusher.Flush()
	st := &streamer{w: w, f: flusher, rc: http.NewResponseController(w)}

	if src.Kind == KindFile {
		m.tailFile(r.Context(), src, offset, st)
		return
	}
	m.tailJournal(r.Context(), src, st)
}

func (m *Module) tailFile(ctx context.Context, src Source, offset int64, st *streamer) {
	if offset == 0 {
		lines, size, err := tailFile(src.Path, tailLines)
		if err != nil {
			return
		}
		offset = size
		if !st.send(lines, offset) {
			return
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if !st.ping() {
				return
			}
		case <-tick.C:
			lines, next, err := readFrom(src.Path, offset)
			if err != nil {
				continue
			}
			if next == 0 && offset != 0 {
				// rotation: start again from the end of the new file
				lines, offset, _ = tailFile(src.Path, tailLines)
				if !st.send(lines, offset) {
					return
				}
				continue
			}
			offset = next
			if !st.send(lines, offset) {
				return
			}
		}
	}
}

// tailJournal polls with a moving --since. No -f, no shell: the argv is built
// by journalArgs and the binary is the literal journalctl.
func (m *Module) tailJournal(ctx context.Context, src Source, st *streamer) {
	since := time.Now().Add(-2 * time.Second).Format("2006-01-02 15:04:05")
	lines, err := journalQuery(ctx, src.Unit, since, tailLines)
	if err != nil {
		m.log.Warn("journal tail failed", "unit", src.Unit, "err", err)
		return
	}
	if !st.send(lines, 0) {
		return
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if !st.ping() {
				return
			}
		case <-tick.C:
			lines, err := journalQuery(ctx, src.Unit, since, tailLines)
			since = time.Now().Add(-1 * time.Second).Format("2006-01-02 15:04:05")
			if err != nil {
				m.log.Warn("journal tail poll failed", "unit", src.Unit, "err", err)
				continue
			}
			if !st.send(lines, 0) {
				return
			}
		}
	}
}

// query reads at most `lines` (default 200, hard cap 2000) from one source.
func (m *Module) query(r *http.Request, src Source) ([]string, error) {
	return m.querySource(r.Context(), src, r.URL.Query().Get("since"), intArg(r, "lines", tailLines))
}

func (m *Module) querySource(ctx context.Context, src Source, since string, limit int) ([]string, error) {
	switch src.Kind {
	case KindFile:
		lines, _, err := tailFile(src.Path, limit)
		if err != nil {
			return nil, err
		}
		return filterSince(lines, since), nil
	case KindJournal:
		return journalQuery(ctx, src.Unit, since, limit)
	}
	return nil, &logErr{code: "args_invalid", msg: "unknown source kind"}
}

func (m *Module) pick(r *http.Request) (Source, int64, error) {
	id := r.URL.Query().Get("source")
	if id == "" {
		return Source{}, 0, &logErr{code: "args_invalid", msg: "source is required"}
	}
	src, ok := m.source(id)
	if !ok {
		return Source{}, 0, &logErr{code: "not_found", msg: "unknown source " + id}
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if offset < 0 {
		offset = 0
	}
	return src, offset, nil
}

func intArg(r *http.Request, name string, def int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n <= 0 {
		return def
	}
	if n > maxLines {
		return maxLines
	}
	return n
}

type logErr struct {
	code string
	msg  string
}

func (e *logErr) Error() string { return e.msg }

func writeLogError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal"
	if le, ok := err.(*logErr); ok {
		code = le.code
		switch code {
		case "args_invalid", "not_file", "not_access_log":
			status = http.StatusUnprocessableEntity
		case "not_found":
			status = http.StatusNotFound
		case "logs_admin_required":
			status = http.StatusForbidden
		case "lifecycle_unavailable", "backup_unavailable", "audit_unavailable":
			status = http.StatusServiceUnavailable
		}
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": map[string]string{"code": code, "msg": err.Error()}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
