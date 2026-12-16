package jobrepo

import (
	"context"
	"database/sql"
	"fmt"
)

// Log budgets. A single line is truncated rather than refused (a stack trace or
// an nginx error dump is still worth reading), and the whole log is a ring.
const (
	// MaxLogLineBytes caps one line; the cut lands on a rune boundary.
	MaxLogLineBytes = 8 << 10
	// MaxLogBytes is the byte budget of the retained window.
	MaxLogBytes = 1 << 20
	// MaxLogLines is the row budget of the retained window.
	MaxLogLines = 2000
	// maxLogPage is the largest Logs page; the default is 200.
	maxLogPage = 1000
)

// TruncateLine clips a line to MaxLogLineBytes. Cutting in the middle of a
// UTF-8 sequence would put a replacement character in the log, so the cut is
// moved back to a rune boundary.
func TruncateLine(s string) string {
	if len(s) <= MaxLogLineBytes {
		return s
	}
	const marker = "… (truncated)"
	cut := MaxLogLineBytes - len(marker)
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + marker
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// AppendLog adds one line and returns its sequence number. seq is per job and
// monotonic, assigned here rather than by the caller so two writers cannot
// choose the same number. ts is the repository clock.
//
// The insert, the ring trim and the job-row counters happen in one transaction:
// a crash between them would leave the row describing a window the table does
// not have. An unknown id is ErrNotFound; a terminal job still accepts a log
// line because a flusher may be one step behind Finish.
func (r *Repo) AppendLog(ctx context.Context, id, level, stream, line string) (int64, error) {
	if level == "" {
		level = "info"
	}
	if stream == "" {
		stream = "stdout"
	}
	line = TruncateLine(line)

	var seq int64
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		exists, err := r.jobExists(ctx, tx, id)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("append log to job %s: %w", id, ErrNotFound)
		}
		err = tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(seq), 0) + 1 FROM job_logs WHERE job_id = ?`, id).Scan(&seq)
		if err != nil {
			return fmt.Errorf("next log seq for %s: %w", id, err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO job_logs
				(job_id, seq, ts, level, stream, line) VALUES (?,?,?,?,?,?)`,
			id, seq, r.nowMillis(), level, stream, line)
		if err != nil {
			return fmt.Errorf("append log to job %s: %w", id, err)
		}
		return r.trimLog(ctx, tx, id)
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// trimLog deletes the oldest rows past either budget and rewrites the window
// counters from the table, which is the truth about what a reader can fetch.
//
// The cut is chosen in one window-function query: number the rows newest first,
// keep the first 2000 whose running byte sum fits, and delete everything older
// than the oldest kept row. This keeps both budgets exactly; estimating from an
// average (the panel's approach) can leave the table over budget.
func (r *Repo) trimLog(ctx context.Context, tx *sql.Tx, id string) error {
	var count, bytes int64
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*),
			COALESCE(SUM(LENGTH(CAST(line AS BLOB))), 0)
		FROM job_logs WHERE job_id = ?`, id).Scan(&count, &bytes)
	if err != nil {
		return fmt.Errorf("measure log of %s: %w", id, err)
	}
	if count > MaxLogLines || bytes > MaxLogBytes {
		var keepFrom sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT MIN(seq) FROM (
				SELECT seq,
				       ROW_NUMBER() OVER (ORDER BY seq DESC) AS rn,
				       SUM(LENGTH(CAST(line AS BLOB))) OVER (ORDER BY seq DESC) AS bytes
				FROM job_logs WHERE job_id = ?)
			WHERE rn <= ? AND bytes <= ?`,
			id, MaxLogLines, MaxLogBytes).Scan(&keepFrom)
		if err != nil {
			return fmt.Errorf("choose log window of %s: %w", id, err)
		}
		if keepFrom.Valid {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM job_logs WHERE job_id = ? AND seq < ?`,
				id, keepFrom.Int64); err != nil {
				return fmt.Errorf("trim log of %s: %w", id, err)
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE jobs SET
			log_bytes = COALESCE((SELECT SUM(LENGTH(CAST(line AS BLOB)))
				FROM job_logs l WHERE l.job_id = jobs.id), 0),
			first_seq = COALESCE((SELECT MIN(seq)
				FROM job_logs l WHERE l.job_id = jobs.id), 0),
			log_truncated = CASE WHEN COALESCE((SELECT MIN(seq)
				FROM job_logs l WHERE l.job_id = jobs.id), 0) > 1
				THEN 1 ELSE 0 END
		WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("update log window of %s: %w", id, err)
	}
	return nil
}

// Logs returns lines with seq > afterSeq in ascending order. limit <= 0 means
// 200 and is capped at 1000. The returned slice is never nil, so a caller can
// range over it without a check. An unknown job id is ErrNotFound.
func (r *Repo) Logs(ctx context.Context, id string, afterSeq int64, limit int) ([]LogLine, error) {
	exists, err := r.jobExists(ctx, r.db, id)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("logs of job %s: %w", id, ErrNotFound)
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > maxLogPage {
		limit = maxLogPage
	}
	rows, err := r.db.QueryContext(ctx, `SELECT seq, ts, level, stream, line
		FROM job_logs WHERE job_id = ? AND seq > ? ORDER BY seq LIMIT ?`,
		id, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("logs of job %s: %w", id, err)
	}
	defer rows.Close()

	out := make([]LogLine, 0, limit)
	for rows.Next() {
		var (
			l  LogLine
			ts int64
		)
		if err := rows.Scan(&l.Seq, &ts, &l.Level, &l.Stream, &l.Line); err != nil {
			return nil, fmt.Errorf("logs of job %s: %w", id, err)
		}
		l.TS = fromMillis(ts)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("logs of job %s: %w", id, err)
	}
	return out, nil
}
