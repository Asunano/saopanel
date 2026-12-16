package cronrepo

// Create/Get/List/Update/Delete: the user-facing lifecycle of one task. The
// version rules are in etag.go and state.go; this file only moves the
// definition and the row.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Create inserts one task and returns the stored row.
//
// Repository-owned fields: node_id (this Repo's id), ResourceVersion (always 1:
// a fresh resource has no earlier version a client could hold), CreatedAt,
// UpdatedAt, and the background run columns (LastRunAt/LastStatus/LastJobID/
// LastBootID start empty: a task that has never run cannot claim it did).
// NextRunAt is the caller's, since the scheduler layer owns the cron parser.
//
// A duplicate id is ErrExists, not an upsert: PUT /v1/cron/tasks/{id} is a
// different endpoint and a repeated POST must not silently replace a task.
func (r *Repo) Create(ctx context.Context, t Task) (Task, error) {
	t, err := normalize(t)
	if err != nil {
		return Task{}, err
	}
	now := r.nowMillis()
	t.ResourceVersion = 1
	t.LastRunAt = time.Time{}
	t.LastStatus = ""
	t.LastJobID = ""
	t.LastBootID = ""
	t.CreatedAt = fromMillis(now)
	t.UpdatedAt = t.CreatedAt

	_, err = r.db.ExecContext(ctx, `INSERT INTO sp_cron_tasks
			(id, node_id, name, expr, command, type, params, backend, enabled,
			 overlap, catch_up, timeout_sec, next_run_at, last_run_at, last_status,
			 last_job_id, last_boot_id, run_as, resource_version, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,0,'','','',?,1,?,?)`,
		t.ID, r.nodeID, t.Name, t.Expr, t.Command, t.Type, t.Params,
		string(t.Backend), boolInt(t.Enabled), string(t.Overlap), boolInt(t.CatchUp),
		t.TimeoutSec, toMillis(t.NextRunAt), t.RunAs, now, now)
	if err != nil {
		if isUnique(err) {
			return Task{}, fmt.Errorf("cron task %s: %w", t.ID, ErrExists)
		}
		return Task{}, fmt.Errorf("create cron task %s: %w", t.ID, err)
	}
	return t, nil
}

// Get returns one task or wraps ErrNotFound.
func (r *Repo) Get(ctx context.Context, id string) (Task, error) {
	return getTask(ctx, r.db, id)
}

// getTask is the shared read. Both handles it is used with (the pool and a
// transaction) satisfy queryer.
func getTask(ctx context.Context, q queryer, id string) (Task, error) {
	t, err := scanTask(q.QueryRowContext(ctx,
		`SELECT `+taskColumns+` FROM sp_cron_tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, fmt.Errorf("cron task %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Task{}, fmt.Errorf("get cron task %s: %w", id, err)
	}
	return t, nil
}

// List returns every task, newest definition first, with the id as the stable
// tie-break. A tasks list is a small set, not a paginated history, so there is
// no limit argument. The result is never nil, so a JSON encoding of an empty
// list is [] rather than null.
func (r *Repo) List(ctx context.Context) ([]Task, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+taskColumns+` FROM sp_cron_tasks ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list cron tasks: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// scanTasks drains a result set. It is shared by List and the due sweep so the
// two can never disagree about how a row is read.
func scanTasks(rows *sql.Rows) ([]Task, error) {
	out := make([]Task, 0, 8)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan cron task: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cron tasks: %w", err)
	}
	return out, nil
}

// updateSet is the definition half of an edit. Every user-visible field the
// scheduler reads is replaced together; the two run counters and created_at are
// deliberately absent, and resource_version moves by exactly one.
const updateSet = `UPDATE sp_cron_tasks SET
		node_id = ?, name = ?, expr = ?, command = ?, type = ?, params = ?,
		backend = ?, enabled = ?, overlap = ?, catch_up = ?, timeout_sec = ?,
		run_as = ?, resource_version = resource_version + 1, updated_at = ?
	WHERE id = ?`

// Update replaces the user-editable definition of an existing task and moves
// resource_version by exactly one. It is the unconditional form: the caller has
// already decided there is no If-Match to honour (fixtures, internal repair).
// The API's conditional PUT uses UpdateWithVersion.
//
// It touches name, expr, command, type, params, backend, enabled, overlap,
// catch_up, timeout_sec and run_as. It does not touch next_run_at (the
// scheduler's fact; a caller that recomputed it calls SetNext, which does not
// move the version), the last_* run columns, CreatedAt, or node_id (restamped
// with this Repo's id, which cannot differ in a single-node database).
//
// The version moves even when the body is identical: a client that retried with
// the same body has still performed a write. Wrap ErrNotFound when the id is
// unknown.
func (r *Repo) Update(ctx context.Context, t Task) (Task, error) {
	return r.writeUpdate(ctx, t, 0)
}

// UpdateWithVersion is Update guarded by the resource_version the caller read
// (the number in the ETag). A stale caller cannot overwrite a newer row: the
// guard is in the WHERE clause, and a 0-row result is ErrVersionConflict (or
// ErrNotFound when the task is gone) with the row untouched.
func (r *Repo) UpdateWithVersion(ctx context.Context, t Task, expectedRV int) (Task, error) {
	if expectedRV <= 0 {
		return Task{}, fmt.Errorf("cronrepo: update task %s: expected resource version is required", t.ID)
	}
	return r.writeUpdate(ctx, t, expectedRV)
}

// writeUpdate is the one UPDATE both forms share. expectedRV <= 0 means no
// guard; otherwise the caller's version becomes a second WHERE term.
func (r *Repo) writeUpdate(ctx context.Context, t Task, expectedRV int) (Task, error) {
	t, err := normalize(t)
	if err != nil {
		return Task{}, err
	}
	query := updateSet
	args := []any{
		r.nodeID, t.Name, t.Expr, t.Command, t.Type, t.Params,
		string(t.Backend), boolInt(t.Enabled), string(t.Overlap), boolInt(t.CatchUp),
		t.TimeoutSec, t.RunAs, r.nowMillis(), t.ID,
	}
	if expectedRV > 0 {
		query += ` AND resource_version = ?`
		args = append(args, expectedRV)
	}
	return r.updateRow(ctx, t.ID, "update cron task", query, expectedRV, args...)
}

// Delete removes the task row and nothing else: its jobs are jobs, with their
// own history, and the repository never cascades into them. A repeated DELETE
// is ErrNotFound rather than a silent success, so the API can answer 404.
func (r *Repo) Delete(ctx context.Context, id string) error {
	return execOne(ctx, r.db, id, "delete cron task",
		`DELETE FROM sp_cron_tasks WHERE id = ?`, id)
}

// DeleteWithVersion is Delete guarded by the version the caller read. A DELETE
// on a stale row is ErrVersionConflict and the row stays; an unknown task is
// ErrNotFound, so the API can tell "already gone" from "somebody else changed
// it first".
func (r *Repo) DeleteWithVersion(ctx context.Context, id string, expectedRV int) error {
	if expectedRV <= 0 {
		return fmt.Errorf("cronrepo: delete task %s: expected resource version is required", id)
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM sp_cron_tasks WHERE id = ? AND resource_version = ?`,
			id, expectedRV)
		if err != nil {
			return fmt.Errorf("delete cron task %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("delete cron task %s: %w", id, err)
		}
		if n == 0 {
			return r.explainMiss(ctx, tx, id, expectedRV)
		}
		return nil
	})
}
