package cronrepo

// The background half: what the scheduler reads (Due, ListDueBoot) and what it
// records after a run (SetNext, SetLastRun, MarkRun, MarkBoot), plus the one
// user write that is not a body replacement (Enabled).
//
// None of the background writes moves resource_version or updated_at. The
// 30-second tick is not a user edit, and an ETag that changed on every tick
// would be worthless; updated_at stays "when a human last changed the
// definition", which is what the (node_id, updated_at) index answers.

import (
	"context"
	"fmt"
	"time"
)

// Due returns the enabled internal tasks whose next run is now or in the past,
// soonest first, capped at limit rows (limit <= 0 means no cap).
//
// Two exclusions are deliberate. backend must be internal: a system task is the
// host crond's, and the agent running it too would run it twice. next_run_at > 0
// must hold: zero means "not scheduled" (@reboot, a task not yet planned), and
// treating it as 1970 would fire those rows on every tick.
func (r *Repo) Due(ctx context.Context, now time.Time, limit int) ([]Task, error) {
	query := `SELECT ` + taskColumns + ` FROM sp_cron_tasks
		WHERE node_id = ? AND enabled = 1 AND backend = 'internal'
		  AND next_run_at > 0 AND next_run_at <= ?
		ORDER BY next_run_at, id`
	args := []any{r.nodeID, toMillis(now)}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("due cron tasks: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// ListDueBoot returns the enabled internal @reboot tasks that have not run on
// bootID yet, ordered by id. A panel restart is not a boot: the boot id is what
// tells them apart, so the same boot never reruns a task and a new boot does.
//
// A task whose last_boot_id is bootID already ran on this boot and is excluded.
func (r *Repo) ListDueBoot(ctx context.Context, bootID string) ([]Task, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+taskColumns+` FROM sp_cron_tasks
		WHERE node_id = ? AND enabled = 1 AND backend = 'internal'
		  AND LOWER(TRIM(expr)) LIKE '@reboot%' AND last_boot_id <> ?
		ORDER BY id`, r.nodeID, bootID)
	if err != nil {
		return nil, fmt.Errorf("list due boot cron tasks: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// SetNext records the next fire time the scheduler computed. It is a background
// write: no resource_version, no updated_at. Wrap ErrNotFound when the id is
// unknown (a task deleted between the tick and the write).
func (r *Repo) SetNext(ctx context.Context, id string, next time.Time) error {
	return execOne(ctx, r.db, id, "set next of cron task",
		`UPDATE sp_cron_tasks SET next_run_at = ? WHERE id = ?`,
		toMillis(next), id)
}

// SetLastRun records how the last run ended, without moving the version or the
// definition timestamp. status is the scheduler's vocabulary (submitted,
// skipped_overlap, missed, failed, ...), stored verbatim.
func (r *Repo) SetLastRun(ctx context.Context, id string, at time.Time, status, jobID string) error {
	return execOne(ctx, r.db, id, "set last run of cron task",
		`UPDATE sp_cron_tasks SET last_run_at = ?, last_status = ?, last_job_id = ?
		WHERE id = ?`, toMillis(at), status, jobID, id)
}

// MarkRun records a tick's outcome and its next fire time in one statement, so
// a crash cannot leave last_run_at advanced with a stale next_run_at (which a
// scheduler would read as "due again" on the next tick). It never moves the
// version or updated_at.
func (r *Repo) MarkRun(ctx context.Context, id, status, jobID string, at, next time.Time) error {
	return execOne(ctx, r.db, id, "mark run of cron task",
		`UPDATE sp_cron_tasks SET last_run_at = ?, last_status = ?, last_job_id = ?,
			next_run_at = ? WHERE id = ?`,
		toMillis(at), status, jobID, toMillis(next), id)
}

// MarkBoot records the boot that ran a @reboot task, so the next agent start on
// the same boot leaves it alone. It also records the run time; it does not
// touch next_run_at (a @reboot task has none) or the version.
func (r *Repo) MarkBoot(ctx context.Context, id, bootID string, at time.Time) error {
	return execOne(ctx, r.db, id, "mark boot of cron task",
		`UPDATE sp_cron_tasks SET last_boot_id = ?, last_run_at = ? WHERE id = ?`,
		bootID, toMillis(at), id)
}

// enableSet is the on/off write: one definition bit plus the version step.
const enableSet = `UPDATE sp_cron_tasks
	SET node_id = ?, enabled = ?, resource_version = resource_version + 1,
		updated_at = ?
	WHERE id = ?`

// Enabled turns a task on or off and moves resource_version by exactly one: the
// enabled flag is part of the definition a client holds. It is the
// unconditional form; the API's enable/disable endpoints use EnabledWithVersion
// so a stale If-Match cannot flip a task somebody else just changed. The
// scheduler recomputes next_run_at when it sees the task on its next tick
// (SetNext, which does not move the version again).
func (r *Repo) Enabled(ctx context.Context, id string, enabled bool) (Task, error) {
	return r.setEnabled(ctx, id, enabled, 0)
}

// EnabledWithVersion is Enabled guarded by the resource_version the caller read.
// A stale caller gets ErrVersionConflict and the flag stays as it was; an
// unknown task is ErrNotFound.
func (r *Repo) EnabledWithVersion(ctx context.Context, id string, enabled bool, expectedRV int) (Task, error) {
	if expectedRV <= 0 {
		return Task{}, fmt.Errorf("cronrepo: set enabled of task %s: expected resource version is required", id)
	}
	return r.setEnabled(ctx, id, enabled, expectedRV)
}

// setEnabled is the one UPDATE both forms share.
func (r *Repo) setEnabled(ctx context.Context, id string, enabled bool, expectedRV int) (Task, error) {
	query := enableSet
	args := []any{r.nodeID, boolInt(enabled), r.nowMillis(), id}
	if expectedRV > 0 {
		query += ` AND resource_version = ?`
		args = append(args, expectedRV)
	}
	return r.updateRow(ctx, id, "set enabled of cron task", query, expectedRV, args...)
}
