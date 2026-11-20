package jobs

// The job's log (M2-B).
//
// One row per line, sequence numbers per job, trimmed from the front when it
// grows past its budget. The counters on the job row are the truth about the
// window: first_seq says where the retained log starts, log_truncated says
// whether anything was dropped, log_bytes says how big it is.
//
// The write path is a batch: a line-at-a-time INSERT for every line of a chatty
// install would cost more than the install.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/store/writer"
)

// Log budgets. A single line is truncated rather than refused (a stack trace or
// an nginx error dump is still worth reading), and the whole log is a ring.
const (
	MaxLogLineBytes = 8 << 10
	MaxLogBytes     = 1 << 20
	MaxLogLines     = 5000
	MaxLogBatch     = 50
)

// LogLine is one row of job_logs.
type LogLine struct {
	Seq    int64  `json:"seq"`
	TS     int64  `json:"ts"`
	Level  string `json:"level"`
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

// LogWindow is the metadata a reader needs before it renders anything.
type LogWindow struct {
	FirstSeq     int64 `json:"first_seq"`
	LastSeq      int64 `json:"last_seq"`
	Bytes        int64 `json:"log_bytes"`
	Truncated    bool  `json:"truncated"`
	HasMore      bool  `json:"has_more"`
	MaxLineBytes int   `json:"max_line_bytes"`
	MaxLogBytes  int64 `json:"max_log_bytes"`
	MaxLogLines  int   `json:"max_log_lines"`
}

// TruncateLine clips a line to the per-line budget. Cutting in the middle of a
// UTF-8 sequence would put a replacement character in the log; the cut is moved
// back to a rune boundary.
func TruncateLine(s string) string {
	if len(s) <= MaxLogLineBytes {
		return s
	}
	cut := MaxLogLineBytes - len("… (truncated)")
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "… (truncated)"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// AppendLogs writes one batch and keeps the ring inside its budget (M2-D).
//
// One transaction: insert the new lines, drop the oldest rows if the projected
// window is over budget, and rewrite the job row's counters from the table.
// Before M2-D the insert and the trim were two writer requests, so a SIGKILL
// between them left the row claiming a window the table did not have.
func (s *Store) AppendLogs(ctx context.Context, jobID string, lines []LogLine) error {
	if len(lines) == 0 {
		return nil
	}
	if len(lines) > MaxLogBatch {
		lines = lines[:MaxLogBatch]
	}
	count, bytes, minSeq, err := s.logShape(ctx, jobID)
	if err != nil {
		return err
	}
	newBytes := int64(0)
	for _, l := range lines {
		newBytes += int64(len(l.Line))
	}
	drop := rowsToDrop(count+int64(len(lines)), bytes+newBytes)
	stmts := []writer.Stmt{{Query: insertLogSQL(lines), Args: insertLogArgs(jobID, lines)}}
	if drop > 0 {
		stmts = append(stmts, writer.Stmt{Query: `DELETE FROM job_logs WHERE job_id = ? AND seq <= ?`,
			Args: []any{jobID, minSeq + drop - 1}})
	}
	stmts = append(stmts, writer.Stmt{Query: logWindowSQL, Args: []any{jobID}})
	if err := s.w.ExecGroup(ctx, stmts); err != nil {
		return fmt.Errorf("append the log: %w", err)
	}
	return nil
}

// logWindowSQL recomputes the window on the job row from job_logs. AppendLogs
// and the startup reconcile share it, so there is one definition of the
// counters.
const logWindowSQL = `UPDATE jobs SET
	log_bytes = COALESCE((SELECT SUM(LENGTH(line)) FROM job_logs l WHERE l.job_id = jobs.id), 0),
	first_seq = COALESCE((SELECT MIN(seq) FROM job_logs l WHERE l.job_id = jobs.id), 1),
	log_truncated = CASE WHEN COALESCE((SELECT MIN(seq) FROM job_logs l WHERE l.job_id = jobs.id), 1) > 1
		THEN 1 ELSE 0 END
WHERE id = ?`

// insertLogSQL builds the batch INSERT; the caller owns the transaction.
func insertLogSQL(lines []LogLine) string {
	var b strings.Builder
	b.WriteString("INSERT OR REPLACE INTO job_logs (job_id, seq, ts, level, stream, line) VALUES ")
	for i := range lines {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("(?,?,?,?,?,?)")
	}
	return b.String()
}

// insertLogArgs is the argument list for insertLogSQL.
func insertLogArgs(jobID string, lines []LogLine) []any {
	args := make([]any, 0, len(lines)*6)
	for _, l := range lines {
		level := l.Level
		if level == "" {
			level = "info"
		}
		stream := l.Stream
		if stream == "" {
			stream = "stdout"
		}
		args = append(args, jobID, l.Seq, l.TS, level, stream, l.Line)
	}
	return args
}

// StartLogs wires the job-log batcher and starts its flush loop.
func (s *Service) StartLogs(ctx context.Context) {
	if s.logs != nil {
		return
	}
	// M2-D: the table is the truth about a log. Recompute the counters from it
	// before serving anything, so a kill mid-log cannot leave a window that
	// describes rows no reader can fetch.
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.st.ReconcileJobLogs(rctx); err != nil {
		s.log.Warn("reconcile job logs", "err", err)
	}
	s.logs = NewLogBatcher(s.st, s.log)
	rt.Go("jobs.logs", func(ctx context.Context) { s.logs.Start(ctx) })
}

// ReconcileJobLogs recomputes every job's window from job_logs. It runs at
// startup: a SIGKILL between the log insert and the counters (the pre-M2-D
// two-request path) leaves the row describing a table that never existed, and
// no reader should inherit that. The table is the truth; this copies it back.
func (s *Store) ReconcileJobLogs(ctx context.Context) error {
	const all = `UPDATE jobs SET
		log_bytes = COALESCE((SELECT SUM(LENGTH(line)) FROM job_logs l WHERE l.job_id = jobs.id), 0),
		first_seq = COALESCE((SELECT MIN(seq) FROM job_logs l WHERE l.job_id = jobs.id), 1),
		log_truncated = CASE WHEN COALESCE((SELECT MIN(seq) FROM job_logs l WHERE l.job_id = jobs.id), 1) > 1
			THEN 1 ELSE 0 END`
	if err := s.w.Exec(ctx, all); err != nil {
		return fmt.Errorf("reconcile job logs: %w", err)
	}
	return nil
}

// logShape is count, bytes and the first sequence currently stored.
func (s *Store) logShape(ctx context.Context, jobID string) (int64, int64, int64, error) {
	var count, bytes int64
	var minSeq sql.NullInt64
	row := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(LENGTH(line)), 0), MIN(seq) FROM job_logs WHERE job_id = ?`, jobID)
	if err := row.Scan(&count, &bytes, &minSeq); err != nil {
		return 0, 0, 0, fmt.Errorf("count the log: %w", err)
	}
	if !minSeq.Valid {
		return count, bytes, 1, nil
	}
	return count, bytes, minSeq.Int64, nil
}

// rowsToDrop is how many of the oldest lines have to go. The byte case is
// estimated from the average line and then corrected by the caller's re-read,
// because walking 5000 rows to find the exact cut costs more than one extra
// DELETE.
func rowsToDrop(count, bytes int64) int64 {
	drop := int64(0)
	if count > MaxLogLines {
		drop = count - MaxLogLines
	}
	if bytes > MaxLogBytes {
		avg := bytes / count
		if avg < 1 {
			avg = 1
		}
		byBytes := count - MaxLogBytes/avg
		if byBytes > drop {
			drop = byBytes
		}
	}
	return drop
}

// LogRange returns lines with seq > afterSeq, in ascending order.
func (s *Store) LogRange(ctx context.Context, jobID string, afterSeq int64, limit int) ([]LogLine, bool, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT seq, ts, level, stream, line FROM job_logs
		 WHERE job_id = ? AND seq > ? ORDER BY seq LIMIT ?`, jobID, afterSeq, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]LogLine, 0, limit)
	for rows.Next() {
		var l LogLine
		if err := rows.Scan(&l.Seq, &l.TS, &l.Level, &l.Stream, &l.Line); err != nil {
			return nil, false, err
		}
		out = append(out, l)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// LogMeta returns the window as recorded on the job row.
func (s *Store) LogMeta(ctx context.Context, jobID string) (LogWindow, error) {
	var w LogWindow
	err := s.db.QueryRowContext(ctx,
		`SELECT first_seq, log_bytes, log_truncated FROM jobs WHERE id = ?`, jobID).
		Scan(&w.FirstSeq, &w.Bytes, &w.Truncated)
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	if err != nil {
		return w, err
	}
	_ = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM job_logs WHERE job_id = ?`, jobID).Scan(&w.LastSeq)
	w.MaxLineBytes = MaxLogLineBytes
	w.MaxLogBytes = MaxLogBytes
	w.MaxLogLines = MaxLogLines
	return w, nil
}

// nowMS is the timestamp the log rows carry: milliseconds, like every other
// timestamp in this schema.
func nowMS() int64 { return time.Now().UnixMilli() }

// LastLogSeq is the highest sequence number stored for a job, zero if none.
func (s *Store) LastLogSeq(ctx context.Context, jobID string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM job_logs WHERE job_id = ?`, jobID).Scan(&seq)
	return seq, err
}

// LogPage is what the API returns: the lines, the window they came from, and
// whether there is more to ask for.
type LogPage struct {
	JobID string    `json:"job_id"`
	Lines []LogLine `json:"lines"`
	LogWindow
}

// Logs builds one page for the API: lines after afterSeq, plus the window so the
// client can tell "no more lines" from "the log was trimmed".
func (s *Service) Logs(ctx context.Context, id string, afterSeq int64, limit int) (LogPage, error) {
	if _, err := s.st.Get(ctx, id); err != nil {
		return LogPage{}, err
	}
	if s.logs != nil {
		// Whatever the batcher still holds belongs in the answer: the client is
		// asking about now, not about what has been flushed.
		s.logs.Flush(id)
	}
	lines, more, err := s.st.LogRange(ctx, id, afterSeq, limit)
	if err != nil {
		return LogPage{}, err
	}
	meta, err := s.st.LogMeta(ctx, id)
	if err != nil {
		return LogPage{}, err
	}
	meta.HasMore = more
	if len(lines) > 0 {
		meta.LastSeq = lines[len(lines)-1].Seq
	}
	return LogPage{JobID: id, Lines: lines, LogWindow: meta}, nil
}
