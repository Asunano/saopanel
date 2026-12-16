package jobrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// jobColumns is the SELECT list of one jobs row. scanJob must match it.
const jobColumns = `id, node_id, kind, target, dest, status, priority,
	idempotency_key, attempt, progress, message, exit_code, cancel_requested,
	spec_json, result_json, runtime_max, log_bytes, log_truncated, first_seq,
	created_at, started_at, finished_at`

// scanJob reads one row in jobColumns order.
func scanJob(row scanner) (Job, error) {
	var (
		j                       Job
		status                  string
		exit                    sql.NullInt64
		cancel, truncated       int
		created, started, ended int64
	)
	err := row.Scan(&j.ID, &j.NodeID, &j.Kind, &j.Target, &j.Dest, &status,
		&j.Priority, &j.IdempotencyKey, &j.Attempt, &j.Progress, &j.Message,
		&exit, &cancel, &j.SpecJSON, &j.ResultJSON, &j.RuntimeMax,
		&j.LogBytes, &truncated, &j.FirstSeq, &created, &started, &ended)
	if err != nil {
		return Job{}, err
	}
	j.Status = Status(status)
	j.CancelRequested = cancel != 0
	j.LogTruncated = truncated != 0
	j.CreatedAt = fromMillis(created)
	j.StartedAt = fromMillis(started)
	j.FinishedAt = fromMillis(ended)
	if exit.Valid {
		v := int(exit.Int64)
		j.ExitCode = &v
	}
	return j, nil
}

// Create inserts one job row. ID is required; a duplicate id is ErrConflict.
//
// The row is stored as the caller described it, with three repository-owned
// fields: node_id is overwritten, status defaults to queued and spec_json
// defaults to "{}" (the column is NOT NULL and an empty object is the honest
// empty spec). A zero CreatedAt is stamped from the injected clock; a non-zero
// one is kept so a test or an import can place the row in the past. attempt is
// the caller's value, normally zero: ClaimNext increments it to 1 on the first
// try.
func (r *Repo) Create(ctx context.Context, j Job) (Job, error) {
	if strings.TrimSpace(j.ID) == "" {
		return Job{}, errors.New("jobrepo: create job: id is required")
	}
	if j.Status == "" {
		j.Status = StatusQueued
	}
	if !j.Status.Valid() {
		return Job{}, fmt.Errorf("jobrepo: create job %s: unknown status %q", j.ID, j.Status)
	}
	if j.SpecJSON == "" {
		j.SpecJSON = "{}"
	}
	if j.CreatedAt.IsZero() {
		j.CreatedAt = r.now()
	}
	j.NodeID = r.nodeID

	_, err := r.db.ExecContext(ctx, `INSERT INTO jobs
			(id, node_id, kind, target, dest, status, priority,
			 idempotency_key, attempt, progress, message, exit_code,
			 cancel_requested, spec_json, result_json, runtime_max,
			 log_bytes, log_truncated, first_seq, created_at, started_at, finished_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, r.nodeID, j.Kind, j.Target, j.Dest, string(j.Status), j.Priority,
		j.IdempotencyKey, j.Attempt, j.Progress, j.Message, nullExit(j.ExitCode),
		boolInt(j.CancelRequested), j.SpecJSON, j.ResultJSON, j.RuntimeMax,
		j.LogBytes, boolInt(j.LogTruncated), j.FirstSeq,
		toMillis(j.CreatedAt), toMillis(j.StartedAt), toMillis(j.FinishedAt))
	if err != nil {
		return Job{}, fmt.Errorf("create job %s: %w", j.ID, classifyWrite(err))
	}
	return r.Get(ctx, j.ID)
}

// Get returns one job or ErrNotFound.
func (r *Repo) Get(ctx context.Context, id string) (Job, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, fmt.Errorf("job %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Job{}, fmt.Errorf("get job %s: %w", id, err)
	}
	return j, nil
}

// List returns the newest jobs first. limit <= 0 means 50 and is capped at 200,
// the same page size the panel's jobs page uses. id breaks created_at ties so
// two rows written in the same millisecond still have a stable order.
func (r *Repo) List(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+jobColumns+` FROM jobs ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()

	out := make([]Job, 0, limit)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("list jobs: %w", err)
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	return out, nil
}

// ActiveForTarget returns the oldest job of kind on target that is still queued
// or running, and false when none is. A caller that queues work for one target
// uses it as the concurrency gate: a second request for the same app, site or
// database finds the job already in flight and answers 409 instead of queueing
// a duplicate.
//
// Terminal rows are history, not holders: a succeeded install does not block
// the next upgrade. The order is oldest first, so the unlikely two-active-rows
// case still names one stable job id rather than a row per call.
func (r *Repo) ActiveForTarget(ctx context.Context, kind, target string) (Job, bool, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs
		 WHERE kind = ? AND target = ? AND status IN (?, ?)
		 ORDER BY created_at ASC, id ASC LIMIT 1`,
		kind, target, string(StatusQueued), string(StatusRunning))
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("active job for %s %q: %w", kind, target, err)
	}
	return j, true, nil
}

// ActiveForTargetPrefix returns the oldest job on target whose kind begins with
// prefix and is still queued or running, and false when none is. It is the
// family gate: the app write surface queues appstore.<action>, and one app holds
// at most one job whichever verb it is, so the lookup cannot be per kind.
//
// The prefix is literal. LIKE's wildcards are escaped and the query declares
// ESCAPE '\', so "appstore." matches only that family even if a kind ever
// contains '%' or '_'. An empty prefix matches every kind on the target.
//
// Terminal rows are history, not holders; the order is oldest first, so the
// unlikely two-active-rows case still names one stable job id.
func (r *Repo) ActiveForTargetPrefix(ctx context.Context, prefix, target string) (Job, bool, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs
		 WHERE target = ? AND status IN (?, ?) AND kind LIKE ? ESCAPE '\'
		 ORDER BY created_at ASC, id ASC LIMIT 1`,
		target, string(StatusQueued), string(StatusRunning), escapeLike(prefix)+"%")
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("active job for kind prefix %q on %q: %w", prefix, target, err)
	}
	return j, true, nil
}

// likeWildcards escapes the three characters SQLite's LIKE reads as syntax. The
// prefix query above declares ESCAPE '\', so a literal '%', '_' or '\' in a
// prefix is matched as that character and not as a pattern.
var likeWildcards = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string { return likeWildcards.Replace(s) }

// ClaimNext takes the next queued job and marks it running in one transaction:
// highest priority first, then the oldest created_at, then id. The attempt
// counter moves to the try number (0 -> 1 on the first claim), started_at is
// stamped, progress/message from a previous try are cleared, and a
// job_attempts row records the try.
//
// It returns ErrNoJob when the queue is empty; that is the dispatcher's normal
// sleep condition, not a database failure.
func (r *Repo) ClaimNext(ctx context.Context) (Job, error) {
	var claimed Job
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM jobs WHERE status = ?
			ORDER BY priority DESC, created_at ASC, id ASC LIMIT 1`,
			string(StatusQueued)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoJob
		}
		if err != nil {
			return fmt.Errorf("claim next job: %w", err)
		}

		now := r.nowMillis()
		res, err := tx.ExecContext(ctx, `UPDATE jobs SET
				status = ?, started_at = ?, finished_at = 0,
				attempt = attempt + 1, progress = 0, message = '',
				exit_code = NULL, result_json = ''
			WHERE id = ? AND status = ?`,
			string(StatusRunning), now, id, string(StatusQueued))
		if err != nil {
			return fmt.Errorf("claim job %s: %w", id, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("claim job %s: %w", id, ErrConflict)
		}

		claimed, err = scanJob(tx.QueryRowContext(ctx,
			`SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id))
		if err != nil {
			return fmt.Errorf("read claimed job %s: %w", id, err)
		}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO job_attempts
				(job_id, attempt, status, started_at, finished_at)
			VALUES (?,?,?,?,0)`,
			id, claimed.Attempt, string(StatusRunning), now)
		if err != nil {
			return fmt.Errorf("record attempt %d of %s: %w", claimed.Attempt, id, err)
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	return claimed, nil
}
