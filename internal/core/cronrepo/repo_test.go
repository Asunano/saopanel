package cronrepo_test

// Shared fixtures for the cronrepo tests. Every test runs against a real empty
// node database created by store.OpenNode — P4c imports no panel rows, so the
// fresh-install schema is the only schema these tests should ever see. The
// clock is injected so timestamps are exact instead of "roughly now".

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/store"
)

// testNodeID is the agent id the fixture repositories stamp on every row.
const testNodeID = "n_7f3a"

// clockStart is the injected "now" of a fresh fixture.
var clockStart = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// fixtureNext is a plausible next fire time (03:00 the following day).
var fixtureNext = time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)

// fakeClock is the Repo's time source.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }
func (c *fakeClock) Set(t time.Time)         { c.t = t }

// newRepo opens a fresh node database and builds a repository stamped with
// testNodeID. The returned clock lets a test move time between two writes that
// must be distinguishable by updated_at.
func newRepo(t *testing.T) (*cronrepo.Repo, *store.DB, *fakeClock) {
	t.Helper()
	db, err := store.OpenNode(context.Background(),
		filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	clk := &fakeClock{t: clockStart}
	return cronrepo.New(db.SQL(), testNodeID, clk.Now), db, clk
}

// sampleTask is a valid internal task definition. The command is a fake argv:
// these tests exercise the table, not the executor.
func sampleTask(id string) cronrepo.Task {
	return cronrepo.Task{
		ID:         id,
		Name:       "task " + id,
		Expr:       "0 3 * * *",
		Command:    "/usr/local/bin/backup --quiet",
		Backend:    cronrepo.BackendInternal,
		Enabled:    true,
		Overlap:    cronrepo.OverlapSkip,
		TimeoutSec: 600,
		NextRunAt:  fixtureNext,
	}
}

// mustCreate inserts one task and fails the test on error.
func mustCreate(t *testing.T, r *cronrepo.Repo, task cronrepo.Task) cronrepo.Task {
	t.Helper()
	out, err := r.Create(context.Background(), task)
	if err != nil {
		t.Fatalf("create cron task %s: %v", task.ID, err)
	}
	return out
}

// wantErr asserts that a returned error wraps the typed sentinel the caller is
// expected to branch on. A raw SQL error must never be the only thing.
func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want errors.Is(..., %v)", err, want)
	}
}

// countTasks reads the row count straight from the table, so an assertion about
// "rejected, not silently replaced" does not trust the repository's own reader.
func countTasks(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(context.Background(),
		`SELECT COUNT(1) FROM sp_cron_tasks`).Scan(&n); err != nil {
		t.Fatalf("count cron tasks: %v", err)
	}
	return n
}

// readOwnership reads node_id and resource_version straight from the table: the
// ownership column is written by the repository and is not part of Task, so the
// only way to see it is to ask the database.
func readOwnership(t *testing.T, db *store.DB, id string) (string, int) {
	t.Helper()
	var (
		nodeID string
		rv     int
	)
	if err := db.SQL().QueryRowContext(context.Background(),
		`SELECT node_id, resource_version FROM sp_cron_tasks WHERE id = ?`, id).
		Scan(&nodeID, &rv); err != nil {
		t.Fatalf("read ownership of %s: %v", id, err)
	}
	return nodeID, rv
}

// getTask reads a task back through the repository.
func getTask(t *testing.T, r *cronrepo.Repo, id string) cronrepo.Task {
	t.Helper()
	task, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get cron task %s: %v", id, err)
	}
	return task
}
