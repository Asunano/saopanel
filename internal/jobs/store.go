package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"saopanel/internal/store/writer"
)

// Store is the SQL half of the job runtime. Writes go through the single
// writer; reads use the same one connection and never hold a cursor while a
// write is queued.
type Store struct {
	db *sql.DB
	w  *writer.Writer
}

// NewStore wires a database and its writer.
func NewStore(db *sql.DB, w *writer.Writer) *Store {
	return &Store{db: db, w: w}
}

const jobColumns = `id, kind, target, dest, node, status, priority, idempotency_key,
	attempt, isolation, progress, message, exit_code, log_path, scope, pid,
	runtime_max, probe_sec, cancel_requested, created_at, started_at, finished_at, command, run_as, spec_json`

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (Job, error) {
	var j Job
	var status string
	var exit sql.NullInt64
	var created, started, finished int64
	var command string
	err := row.Scan(&j.ID, &j.Kind, &j.Target, &j.Dest, &j.Node, &status, &j.Priority,
		&j.IdempotencyKey, &j.Attempt, &j.Isolation, &j.Progress, &j.Message, &exit,
		&j.LogPath, &j.Scope, &j.PID, &j.RuntimeMaxSec, &j.ProbeSec,
		&j.CancelRequested, &created, &started, &finished, &command, &j.RunAs, &j.SpecJSON)
	if err != nil {
		return Job{}, err
	}
	if command != "" {
		_ = json.Unmarshal([]byte(command), &j.Command)
	}
	j.Status = Status(status)
	j.CreatedAt = fromMS(created)
	j.StartedAt = fromMS(started)
	j.FinishedAt = fromMS(finished)
	if exit.Valid {
		v := int(exit.Int64)
		j.ExitCode = &v
	}
	return j, nil
}

func toMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// Insert adds one queued job.
func (s *Store) Insert(ctx context.Context, j Job) error {
	err := s.w.Exec(ctx, `INSERT INTO jobs (`+jobColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.Kind, j.Target, j.Dest, j.Node, string(j.Status), j.Priority,
		j.IdempotencyKey, j.Attempt, j.Isolation, j.Progress, j.Message, nullExit(j.ExitCode),
		j.LogPath, j.Scope, j.PID, j.RuntimeMaxSec, j.ProbeSec, j.CancelRequested,
		toMS(j.CreatedAt), toMS(j.StartedAt), toMS(j.FinishedAt), encodeCommand(j.Command), j.RunAs,
		encodeSpec(j.SpecJSON))
	return err
}

func encodeSpec(raw string) string {
	if raw == "" {
		return "{}"
	}
	return raw
}

func nullExit(code *int) any {
	if code == nil {
		return nil
	}
	return *code
}

// Get returns one job.
func (s *Store) Get(ctx context.Context, id string) (Job, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return j, err
}

// List returns the newest jobs first.
func (s *Store) List(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+jobColumns+` FROM jobs ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Job, 0, limit)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// FindIdem returns the newest job with this key created after since.
func (s *Store) FindIdem(ctx context.Context, key string, since time.Time) (Job, bool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs
		 WHERE idempotency_key = ? AND created_at >= ?
		 ORDER BY created_at DESC LIMIT 1`, key, toMS(since))
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	return j, true, nil
}

// Active counts starting/running jobs by kind and node. isHeavy decides which
// kinds count against the one-heavy-job-per-node rule.
func (s *Store) Active(ctx context.Context, isHeavy func(Kind) bool) (Active, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT kind, node FROM jobs WHERE status IN ('starting','running')`)
	if err != nil {
		return Active{}, err
	}
	defer rows.Close()

	a := Active{ByKind: make(map[Kind]int), ByNode: make(map[string]int), HeavyByNode: make(map[string]int)}
	for rows.Next() {
		var kind, node string
		if err := rows.Scan(&kind, &node); err != nil {
			return Active{}, err
		}
		a.Total++
		a.ByKind[Kind(kind)]++
		a.ByNode[node]++
		if isHeavy(Kind(kind)) {
			a.HeavyByNode[node]++
		}
	}
	return a, rows.Err()
}

// Active is the capacity snapshot the dispatcher compares against its limits.
type Active struct {
	Total       int
	ByKind      map[Kind]int
	ByNode      map[string]int
	HeavyByNode map[string]int
}

// NextQueued returns the highest-priority queued job accepted by ok and moves
// it to starting in one guarded update. The guard makes a double claim a no-op
// instead of two processes for one job.
func (s *Store) NextQueued(ctx context.Context, now time.Time, ok func(Job) bool) (Job, bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE status = 'queued'
		 ORDER BY priority DESC, created_at ASC LIMIT 50`)
	if err != nil {
		return Job{}, false, err
	}
	var candidates []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			rows.Close()
			return Job{}, false, err
		}
		candidates = append(candidates, j)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Job{}, false, err
	}
	rows.Close()

	for _, j := range candidates {
		if !ok(j) {
			continue
		}
		n, err := s.w.ExecResult(ctx,
			`UPDATE jobs SET status = 'starting', started_at = ? WHERE id = ? AND status = 'queued'`,
			toMS(now), j.ID)
		if err != nil {
			return Job{}, false, err
		}
		if n == 0 {
			continue
		}
		j.Status = StatusStarting
		j.StartedAt = now
		_ = s.w.Exec(ctx, `INSERT OR REPLACE INTO job_attempts
			(job_id, attempt, status, started_at) VALUES (?,?,?,?)`,
			j.ID, j.Attempt, string(StatusStarting), toMS(now))
		return j, true, nil
	}
	return Job{}, false, nil
}

// SetLogPath stores the relative log location before the child starts, so a
// failure to start still points at the runner log.
func (s *Store) SetLogPath(ctx context.Context, id, rel string) error {
	return s.w.Exec(ctx, `UPDATE jobs SET log_path=? WHERE id=?`, rel, id)
}

// MarkRunning records the process identity and isolation mode.
func (s *Store) MarkRunning(ctx context.Context, id, scope, isolation string, pid int) error {
	return s.w.Exec(ctx,
		`UPDATE jobs SET status='running', scope=?, isolation=?, pid=? WHERE id=?`,
		scope, isolation, pid, id)
}

// Finish writes a terminal state. It refuses to overwrite a state that already
// moved on, so a watcher and a cancel path cannot fight over the same row.
func (s *Store) Finish(ctx context.Context, id string, st Status, code *int, msg string, now time.Time) error {
	if err := s.w.Exec(ctx,
		`UPDATE jobs SET status=?, exit_code=?, message=?, finished_at=?
		 WHERE id=? AND status IN ('starting','running')`,
		string(st), nullExit(code), msg, toMS(now), id); err != nil {
		return err
	}
	return s.w.Exec(ctx,
		`UPDATE job_attempts SET status=?, exit_code=?, message=?, finished_at=?
		 WHERE job_id=? AND attempt=(SELECT attempt FROM jobs WHERE id=?)`,
		string(st), nullExit(code), msg, toMS(now), id, id)
}

// CancelQueued finishes a job that never got a process.
func (s *Store) CancelQueued(ctx context.Context, id string, now time.Time) (bool, error) {
	n, err := s.w.ExecResult(ctx,
		`UPDATE jobs SET status='canceled', cancel_requested=1, message='canceled before start',
		 finished_at=? WHERE id=? AND status='queued'`, toMS(now), id)
	return n == 1, err
}

// RequestCancel flags a running job for the killer.
func (s *Store) RequestCancel(ctx context.Context, id string, now time.Time) error {
	return s.w.Exec(ctx,
		`UPDATE jobs SET cancel_requested=1, message='cancel requested' WHERE id=? AND status IN ('starting','running')`,
		id)
}

// Requeue moves a terminal job back to queued and bumps the attempt.
func (s *Store) Requeue(ctx context.Context, id string, now time.Time) (bool, error) {
	n, err := s.w.ExecResult(ctx,
		`UPDATE jobs SET status='queued', attempt=attempt+1, progress=0, message='',
		 exit_code=NULL, scope='', pid=0, cancel_requested=0,
		 started_at=0, finished_at=0, isolation=''
		 WHERE id=? AND status IN ('failed','canceled','timeout')`, id)
	return n == 1, err
}

// RecoverOrphans marks jobs left mid-flight by a previous panel process. Their
// child may still be running, but no watcher exists to finalise it; calling it
// failed is honest and makes the job retryable.
func (s *Store) RecoverOrphans(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET status='failed', message='panel restarted before the job finished',
		 finished_at=? WHERE status IN ('starting','running')`, toMS(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Count is used by tests and by the jobs page totals.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM jobs`).Scan(&n)
	return n, err
}

// encodeCommand stores an argv as JSON, or "[]" when there is none: the column is
// NOT NULL, and an empty array is the honest empty value.
func encodeCommand(argv []string) string {
	if len(argv) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(argv)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// Retention: a finished job is history, and history has a size.
//
// The rule is "seven days, or the newest hundred, whichever keeps more": a busy
// week must not delete today's failures just because it produced a thousand rows,
// and a quiet month must not keep a thousand rows for being recent.
//
// The log goes with the row. job_logs has no meaning without its job, and leaving
// it behind would grow the database by exactly the amount the per-job budget was
// meant to bound. Logs are deleted first: an interrupted purge then leaves a job
// whose log is gone, not a log whose job is gone.
func (s *Store) PurgeFinished(ctx context.Context, olderThan time.Time, keep int) (int, error) {
	if keep < 0 {
		keep = 0
	}
	doomed := `status IN ('succeeded','failed','canceled','timeout','skipped')
		AND finished_at > 0 AND finished_at < ?
		AND id NOT IN (SELECT id FROM jobs
			WHERE status IN ('succeeded','failed','canceled','timeout','skipped')
			  AND finished_at > 0
			ORDER BY finished_at DESC LIMIT ?)`
	if _, err := s.w.ExecResult(ctx,
		`DELETE FROM job_logs WHERE job_id IN (SELECT id FROM jobs WHERE `+doomed+`)`,
		toMS(olderThan), keep); err != nil {
		return 0, err
	}
	n, err := s.w.ExecResult(ctx, `DELETE FROM jobs WHERE `+doomed, toMS(olderThan), keep)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}
