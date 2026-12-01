// Package cronstore keeps sp_cron_tasks: the scheduled tasks and their next run.
package cronstore

import (
	"context"
	"database/sql"
	"encoding/json"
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
	// StatusMissed is a window that came and went while the panel was not in a
	// position to run it.
	StatusMissed = "missed"
)

// ErrNotFound is returned for an unknown task id.
var ErrNotFound = errors.New("cron task not found")

// ErrInvalid is a bad task definition: the API reports it as a bad argument.
type ErrInvalid struct{ Why string }

func (e *ErrInvalid) Error() string { return e.Why }

// RunAs is who the task runs as. The zero value is the unprivileged service
// user, never root: a root run is a human decision that the row has to state.
const (
	RunAsService = "saopanel"
	RunAsRoot    = "root"
)

// Task is one row.
type Task struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Expr    string `json:"expr"`
	Command string `json:"command"`
	// Type is shell, backup, url or log. An old row has no opinion and reads as
	// shell, which is exactly what it ran before this column existed.
	Type    cron.TaskType `json:"type"`
	Params  cron.Params   `json:"params"`
	Backend Backend       `json:"backend"`
	Enabled bool          `json:"enabled"`
	Overlap Overlap       `json:"overlap"`
	// CatchUp decides what a missed window does. The default is to skip it: a
	// backup that should have run at 03:00 is not more correct at 09:00, and a
	// pile of catch-up runs after an outage is how a box falls over.
	CatchUp    bool   `json:"catch_up"`
	TimeoutSec int    `json:"timeout_sec"`
	NextRunAt  int64  `json:"next_run_at"`
	LastRunAt  int64  `json:"last_run_at"`
	LastStatus string `json:"last_status"`
	LastJobID  string `json:"last_job_id"`
	// LastBootID is the boot that last ran this task. @reboot means "once per
	// boot", so a panel restart must not re-run it: the boot id tells them apart.
	LastBootID string `json:"last_boot_id,omitempty"`
	// RunAs is the user the job executes as. It is not a free-form string: the
	// store only accepts the service user or root, and root is gated by the API.
	RunAs     string `json:"run_as"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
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
	if err := normalizeType(&t); err != nil {
		return Task{}, err
	}
	if _, err := cron.Parse(t.Expr); err != nil {
		// The parser already names the field; do not bury it.
		return Task{}, &ErrInvalid{err.Error()}
	}
	if err := normalizeRun(&t); err != nil {
		return Task{}, err
	}
	return t, nil
}

// normalizeType validates the id, fills the type default and checks the payload
// against that type. A command belongs to a shell task and nowhere else.
func normalizeType(t *Task) error {
	t.Type = cron.TaskType(strings.TrimSpace(string(t.Type)))
	if t.Type == "" {
		// Compatibility: every row written before task types existed was a shell
		// task, and it must keep running as one.
		t.Type = cron.TypeShell
	}
	if t.ID == "" {
		return &ErrInvalid{"id is required"}
	}
	if len(t.ID) > 64 || strings.ContainsAny(t.ID, " \t/\\") {
		return &ErrInvalid{"id must be a short name without spaces or slashes"}
	}
	params := t.Params
	params.Type = string(t.Type)
	params, err := cron.NormalizeParams(params)
	if err != nil {
		return &ErrInvalid{err.Error()}
	}
	t.Params = params
	if t.Type == cron.TypeShell {
		if t.Command == "" {
			return &ErrInvalid{"command is required for a shell task"}
		}
	} else {
		// A non-shell task is not an argv. Keeping a command would let the UI
		// show one thing and the child run another.
		t.Command = ""
	}
	return nil
}

// normalizeRun validates the scheduling knobs, whose bounds depend on the type:
// an HTTP check gets minutes, a backup gets hours.
func normalizeRun(t *Task) error {
	switch t.Backend {
	case "":
		t.Backend = BackendInternal
	case BackendInternal, BackendSystem:
	default:
		return &ErrInvalid{"backend must be internal or system"}
	}
	switch t.Overlap {
	case "":
		t.Overlap = OverlapSkip
	case OverlapSkip, OverlapAllow:
	default:
		return &ErrInvalid{"overlap must be skip or allow"}
	}
	maxTimeout := 7200
	if t.Type == cron.TypeURL {
		maxTimeout = 300
	}
	if t.TimeoutSec <= 0 {
		// An HTTP check that waits an hour is a broken check, not a slow one.
		t.TimeoutSec = 3600
		if t.Type == cron.TypeURL {
			t.TimeoutSec = 30
		}
	}
	if t.TimeoutSec > maxTimeout {
		return &ErrInvalid{fmt.Sprintf("timeout_sec must be at most %d for a %s task", maxTimeout, t.Type)}
	}
	switch t.RunAs {
	case "":
		// The common case, and the safe one: a task that needs root has to say so.
		t.RunAs = RunAsService
	case RunAsService, RunAsRoot:
	default:
		return &ErrInvalid{"run_as must be saopanel or root"}
	}
	if t.RunAs == RunAsRoot && t.Name == "" {
		// A root task is confirmed by typing its name; without one there is
		// nothing for the operator to type and nothing to recognise in a list.
		return &ErrInvalid{"a root task needs a name"}
	}
	return nil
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
			(id, name, expr, command, type, params, backend, enabled, overlap, catch_up, timeout_sec,
			 next_run_at, last_run_at, last_status, last_job_id, last_boot_id, run_as,
			 created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, expr=excluded.expr, command=excluded.command,
			type=excluded.type, params=excluded.params,
			backend=excluded.backend, enabled=excluded.enabled, overlap=excluded.overlap,
			catch_up=excluded.catch_up, timeout_sec=excluded.timeout_sec,
			next_run_at=excluded.next_run_at, run_as=excluded.run_as,
			updated_at=excluded.updated_at`,
		t.ID, t.Name, t.Expr, t.Command, string(t.Type), encodeParams(t.Params),
		string(t.Backend), boolInt(t.Enabled), string(t.Overlap),
		boolInt(t.CatchUp), t.TimeoutSec, t.NextRunAt, t.LastRunAt, t.LastStatus,
		t.LastJobID, t.LastBootID, t.RunAs, t.CreatedAt, t.UpdatedAt)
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

// All is List under the name the scheduler uses for the @reboot sweep.
func (s *Store) All(ctx context.Context) ([]Task, error) { return s.List(ctx) }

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
		// @reboot has no next time: it fires when the scheduler starts, not on a
		// clock, so the column stays zero and Due() never selects it.
		return 0, nil
	}
	return next.UnixMilli(), nil
}

const columns = `id, name, expr, command, type, params, backend, enabled, overlap, catch_up, timeout_sec,
	next_run_at, last_run_at, last_status, last_job_id, last_boot_id, run_as, created_at, updated_at`

func scanTask(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var backend, overlap, typeName, paramsJSON string
	var enabled, catchUp int64
	err := row.Scan(&t.ID, &t.Name, &t.Expr, &t.Command, &typeName, &paramsJSON,
		&backend, &enabled, &overlap, &catchUp,
		&t.TimeoutSec, &t.NextRunAt, &t.LastRunAt, &t.LastStatus, &t.LastJobID,
		&t.LastBootID, &t.RunAs, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return Task{}, err
	}
	t.Backend = Backend(backend)
	t.Overlap = Overlap(overlap)
	t.Type = cron.TaskType(typeName)
	if t.Type == "" {
		t.Type = cron.TypeShell
	}
	if paramsJSON != "" && paramsJSON != "{}" {
		_ = json.Unmarshal([]byte(paramsJSON), &t.Params)
	}
	t.Enabled = enabled == 1
	t.CatchUp = catchUp == 1
	return t, nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// MarkBoot records the boot that ran a @reboot task, so the next panel start on the
// same boot leaves it alone.
func (s *Store) MarkBoot(ctx context.Context, id, bootID string, now time.Time) error {
	return s.w.Exec(ctx, `UPDATE sp_cron_tasks SET last_boot_id = ?, last_run_at = ?, updated_at = ?
		WHERE id = ?`, bootID, now.UnixMilli(), now.UnixMilli(), id)
}
