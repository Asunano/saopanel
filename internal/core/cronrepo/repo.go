// Package cronrepo is the agent-side repository for the node's scheduled tasks,
// sp_cron_tasks (migrations/node/0008_cron.sql).
//
// It is a storage layer and nothing else:
//
//   - A row is a task definition plus what the last run did. The scheduler
//     above this package decides when a task is due, computes next_run_at from
//     expr, and records how a run ended. This package does not parse a cron
//     expression, does not create jobs and does not read /proc.
//   - node_id is the id the Repo was built with. A node database belongs to
//     exactly one agent, so the column is written from the repository and a
//     caller cannot choose it (agent-data-ownership §2.8). Task has no field
//     for it, which is the strongest form of that rule.
//   - Two kinds of write, one counter. A fresh task starts at version 1; Update
//     and Enabled are user edits and move it by exactly one; SetNext/SetLastRun/
//     MarkRun/MarkBoot are background writes and never do. A tick every 30
//     seconds must not invalidate every ETag a client holds.
//   - The user edits have a conditional form (UpdateWithVersion,
//     EnabledWithVersion, DeleteWithVersion) that carries the expected
//     resource_version in the WHERE clause. A stale caller gets
//     ErrVersionConflict and the row is untouched, which is what makes If-Match
//     a real guard rather than a read-then-write race. The unconditional forms
//     are for fixtures and internal repair.
//   - updated_at follows the same split: it says when the definition last
//     changed, so a background write leaves it alone. The (node_id, updated_at)
//     index therefore answers "what did a human change recently" and does not
//     churn once per tick.
//   - This is not the panel's old cronstore: it was bound to the panel schema
//     (no node_id, no resource_version) and to the panel's writer queue, and
//     P7-3/P7-5 deleted it with sp_cron_tasks. The node write path stays
//     separate (docs/plan/16, §1.2).
package cronrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Typed failures. Callers translate these into API codes; a raw driver error is
// never the only thing they get for a state the API has a name for.
var (
	// ErrNotFound is an unknown task id, or a write that targeted a row that is
	// not there. The API answers 404 cron_task_not_found.
	ErrNotFound = errors.New("cronrepo: not found")
	// ErrExists is a create that reused an existing id. The API answers
	// 409 cron_conflict.
	ErrExists = errors.New("cronrepo: exists")
	// ErrVersionConflict is an If-Match/expected_version mismatch: the row
	// exists but another write moved resource_version first. The API answers
	// 409; the row is left untouched, so the client can re-read and retry.
	ErrVersionConflict = errors.New("cronrepo: resource version conflict")
)

// Repo reads and writes the node's scheduled-task table through one database
// handle.
//
// The zero value is not usable. A Repo is safe for concurrent use: every write
// is one transaction or one statement, and the node database is pinned to a
// single connection by store.OpenNode.
type Repo struct {
	db     *sql.DB
	nodeID string
	now    func() time.Time
}

// New builds a repository. nodeID is the agent's own id and is written to every
// row. now is injected so tests and fixtures get deterministic timestamps; nil
// means time.Now.
func New(db *sql.DB, nodeID string, now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{db: db, nodeID: nodeID, now: now}
}

// NodeID is the identity this repository stamps on writes.
func (r *Repo) NodeID() string { return r.nodeID }

// nowMillis is the one clock read a write performs, in the representation the
// schema stores (INTEGER unix milliseconds).
func (r *Repo) nowMillis() int64 { return r.now().UTC().UnixMilli() }

// inTx runs fn inside one transaction and rolls back on the first error. Every
// write that returns a row reads it inside the same transaction, so the
// resource_version a caller gets back is the one this call wrote rather than a
// later background write. fn must use only tx: a query through the pool would
// wait for the connection the transaction holds.
func (r *Repo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("cronrepo: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cronrepo: commit: %w", err)
	}
	return nil
}

// queryer is the subset of *sql.DB and *sql.Tx a shared read needs, so the same
// helper serves a one-shot call and the inside of a transaction.
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// execer is the Exec half shared by *sql.DB and *sql.Tx.
type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// scanner is the Scan half shared by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// updateRow runs one UPDATE and returns the stored row.
//
// expectedRV <= 0 means the caller asked for an unconditional write (Update and
// Enabled), and a 0-row result can only be ErrNotFound. A positive expectedRV
// was copied into the WHERE clause by the caller; a 0-row result is then either
// "the task is gone" or "somebody else wrote first", and explainMiss decides.
func (r *Repo) updateRow(ctx context.Context, id, what, query string, expectedRV int, args ...any) (Task, error) {
	var out Task
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("%s %s: %w", what, id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("%s %s: %w", what, id, err)
		}
		if n == 0 {
			if expectedRV > 0 {
				return r.explainMiss(ctx, tx, id, expectedRV)
			}
			return fmt.Errorf("cron task %s: %w", id, ErrNotFound)
		}
		out, err = getTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return out, nil
}

// explainMiss decides between "the task is gone" and "somebody else wrote
// first" after a version-guarded statement matched no row.
func (r *Repo) explainMiss(ctx context.Context, q queryer, id string, expectedRV int) error {
	var current int
	err := q.QueryRowContext(ctx,
		`SELECT resource_version FROM sp_cron_tasks WHERE id = ?`, id).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("cron task %s: %w", id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("lookup cron task %s: %w", id, err)
	}
	return fmt.Errorf("cron task %s: expected resource version %d, current %d: %w",
		id, expectedRV, current, ErrVersionConflict)
}

// execOne runs an UPDATE and turns "no row changed" into ErrNotFound. The
// caller passes the same id it used as the WHERE key so the message names it.
func execOne(ctx context.Context, q execer, id, what, query string, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	if n == 0 {
		return fmt.Errorf("cron task %s: %w", id, ErrNotFound)
	}
	return nil
}

// isUnique reports a SQLite primary-key/unique violation. The match is on the
// message rather than a driver error type: the text is stable across modernc and
// mattn, and this package must not depend on which driver registered the
// "sqlite" name.
func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// fromMillis reads a stored unix-millisecond timestamp. Zero means "not set"
// (never run) or "not scheduled", not 1970.
func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// toMillis stores a zero time as 0, the schema's "not set".
func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixMilli()
}

// boolInt is the schema's boolean representation (SQLite has no bool).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
