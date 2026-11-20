// Package cronstore keeps sp_cron_tasks: the scheduled tasks and their next run.
package cronstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/cron"
	"saopanel/internal/store/writer"
)

// Backend is who runs the task.
type Backend string

const (
	// BackendInternal runs the task from the panel's own ticker. It needs nothing
	// from the host, which is the point: a minimal box without cron still works.
	BackendInternal Backend = "internal"
	// BackendSystem hands the task to the host's crond.
	BackendSystem Backend = "system"
)

// Overlap decides what a tick does while the previous run is still going.
type Overlap string

const (
	// OverlapSkip drops the tick and records skipped_overlap.
	OverlapSkip Overlap = "skip"
	// OverlapAllow starts anyway.
	OverlapAllow Overlap = "allow"
)

// Status values a task reports for its last tick.
const (
	StatusSkippedOverlap = "skipped_overlap"
	StatusSubmitted      = "submitted"
)

// ErrNotFound is returned for an unknown task id.
var ErrNotFound = errors.New("cron task not found")

// ErrInvalid is a bad task definition: the API reports it as a bad argument.
type ErrInvalid struct{ Why string }

func (e *ErrInvalid) Error() string { return e.Why }

// Task is one row.
type Task struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Expr       string  `json:"expr"`
	Command    string  `json:"command"`
	Backend    Backend `json:"backend"`
	Enabled    bool    `json:"enabled"`
	Overlap    Overlap `json:"overlap"`
	TimeoutSec int     `json:"timeout_sec"`
	NextRunAt  int64   `json:"next_run_at"`
	LastRunAt  int64   `json:"last_run_at"`
	LastStatus string  `json:"last_status"`
	LastJobID  string  `json:"last_job_id"`
	CreatedAt  int64   `json:"created_at"`
	UpdatedAt  int64   `json:"updated_at"`
}

// Store reads and writes sp_cron_tasks.
type Store struct {
	db  *sql.DB
	w   *writer.Writer
	now func() time.Time
}

// New builds a store.
func New(db *sql.DB, w *writer.Writer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Normalize validates a task and fills the defaults.
func Normalize(t Task) (Task, error) {
	t.ID = strings.TrimSpace(t.ID)
	t.Name = strings.TrimSpace(t.Name)
	t.Command = strings.TrimSpace(t.Command)
	t.Expr = strings.TrimSpace(t.Expr)
	if t.ID == "" {
		return Task{}, &ErrInvalid{"id is required"}
	}
	if len(t.ID) > 64 || strings.ContainsAny(t.ID, " \t/\\") {
		return Task{}, &ErrInvalid{"id must be a short name without spaces or slashes"}
	}
	if t.Command == "" {
		return Task{}, &ErrInvalid{"command is required"}
	}
	if _, err := cron.Parse(t.Expr); err != nil {
		// The parser already names the field; do not bury it.
		return Task{}, &ErrInvalid{err.Error()}
	}
	switch t.Backend {
	case "":
		t.Backend = BackendInternal
	case BackendInternal, BackendSystem:
	default:
		return Task{}, &ErrInvalid{"backend must be internal or system"}
	}
	switch t.Overlap {
	case "":
		t.Overlap = OverlapSkip
	case OverlapSkip, OverlapAllow:
	default:
		return Task{}, &ErrInvalid{"overlap must be skip or allow"}
	}
	if t.TimeoutSec <= 0 {
		t.TimeoutSec = 300
	}
	if t.TimeoutSec > 3600 {
		return Task{}, &ErrInvalid{"timeout_sec must be at most 3600"}
	}
	return t, nil
}

// Save inserts or updates a task and recomputes its next run.
func (s *Store) Save(ctx context.Context, t Task) (Task, error) {
	t, err := Normalize(t)
	if err != nil {
		return Task{}, err
	}
	next, err := nextRun(t.Expr, t.Enabled, s.now())
	if err != nil {
		return Task{}, err
	}
	t.NextRunAt = next
	t.UpdatedAt = s.now().UnixMilli()
	if t.CreatedAt == 0 {
		t.CreatedAt = t.UpdatedAt
	}
	err = s.w.Exec(ctx, `INSERT INTO sp_cron_tasks
			(id, name, expr, command, backend, enabled, overlap, timeout_sec,
			 next_run_at, last_run_at, last_status, last_job_id, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, expr=excluded.expr, command=excluded.command,
			backend=excluded.backend, enabled=excluded.enabled, overlap=excluded.overlap,
			timeout_sec=excluded.timeout_sec, next_run_at=excluded.next_run_at,
			updated_at=excluded.updated_at`,
		t.ID, t.Name, t.Expr, t.Command, string(t.Backend), boolInt(t.Enabled), string(t.Overlap),
		t.TimeoutSec, t.NextRunAt, t.LastRunAt, t.LastStatus, t.LastJobID, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return Task{}, fmt.Errorf("save cron task: %w", err)
	}
	return t, nil
}

// Get returns one task.
func (s *Store) Get(ctx context.Context, id string) (Task, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM sp_cron_tasks WHERE id = ?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// List returns every task, newest first.
func (s *Store) List(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM sp_cron_tasks ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Task, 0, 8)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Delete removes a task.
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.w.Exec(ctx, `DELETE FROM sp_cron_tasks WHERE id = ?`, id)
}

// Due returns the internal tasks whose next run is now or in the past.
func (s *Store) Due(ctx context.Context, now time.Time) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+`
		FROM sp_cron_tasks
		WHERE enabled = 1 AND backend = 'internal' AND next_run_at > 0 AND next_run_at <= ?
		ORDER BY next_run_at`, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Task, 0, 4)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// MarkRun records what a tick did and moves next_run_at forward.
func (s *Store) MarkRun(ctx context.Context, id, status, jobID string, now time.Time) error {
	t, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	next, err := nextRun(t.Expr, t.Enabled, now)
	if err != nil {
		return err
	}
	return s.w.Exec(ctx, `UPDATE sp_cron_tasks
		SET last_run_at = ?, last_status = ?, last_job_id = ?, next_run_at = ?, updated_at = ?
		WHERE id = ?`,
		now.UnixMilli(), status, jobID, next, now.UnixMilli(), id)
}

// nextRun is the next fire time, or zero for a disabled task.
func nextRun(expr string, enabled bool, now time.Time) (int64, error) {
	if !enabled {
		return 0, nil
	}
	sched, err := cron.Parse(expr)
	if err != nil {
		return 0, &ErrInvalid{err.Error()}
	}
	next, ok := sched.Next(now)
	if !ok {
		return 0, nil
	}
	return next.UnixMilli(), nil
}

const columns = `id, name, expr, command, backend, enabled, overlap, timeout_sec,
	next_run_at, last_run_at, last_status, last_job_id, created_at, updated_at`

func scanTask(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var backend, overlap string
	var enabled int64
	err := row.Scan(&t.ID, &t.Name, &t.Expr, &t.Command, &backend, &enabled, &overlap,
		&t.TimeoutSec, &t.NextRunAt, &t.LastRunAt, &t.LastStatus, &t.LastJobID,
		&t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return Task{}, err
	}
	t.Backend = Backend(backend)
	t.Overlap = Overlap(overlap)
	t.Enabled = enabled == 1
	return t, nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
