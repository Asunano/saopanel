package jobrepo_test

// Shared fixtures for the jobrepo tests. Every test runs against a real empty
// node database created by store.OpenNode — P4a imports no panel rows, so the
// fresh-install schema is the only schema these tests should ever see. The
// clock is injected so timestamps are exact instead of "roughly now".

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// newRepo opens a fresh node database and builds a repository stamped with
// nodeID. The clock starts at a fixed instant so comparisons are exact.
func newRepo(t *testing.T, nodeID string) (*jobrepo.Repo, *store.DB, *fakeClock) {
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
	clk := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	return jobrepo.New(db.SQL(), nodeID, clk.Now), db, clk
}

func sampleJob(id string) jobrepo.Job {
	return jobrepo.Job{ID: id, Kind: "probe", Target: "site:" + id, Priority: 1}
}

func mustCreate(t *testing.T, r *jobrepo.Repo, j jobrepo.Job) jobrepo.Job {
	t.Helper()
	out, err := r.Create(context.Background(), j)
	if err != nil {
		t.Fatalf("create job %s: %v", j.ID, err)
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

func countRows(t *testing.T, db *store.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func intPtr(v int) *int { return &v }

func TestCreateGetList(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()

	first := mustCreate(t, r, sampleJob("j1"))
	if first.Status != jobrepo.StatusQueued || first.NodeID != "n_test" {
		t.Errorf("created status/node = %q/%q, want queued/n_test", first.Status, first.NodeID)
	}
	if first.Attempt != 0 || first.Progress != 0 || first.CancelRequested {
		t.Errorf("created attempt/progress/cancel = %d/%d/%v, want 0/0/false",
			first.Attempt, first.Progress, first.CancelRequested)
	}
	if first.SpecJSON != "{}" || first.ResultJSON != "" {
		t.Errorf("created spec/result = %q/%q, want {}/''", first.SpecJSON, first.ResultJSON)
	}
	if !first.CreatedAt.Equal(clk.Now()) {
		t.Errorf("created_at = %v, want the injected clock %v", first.CreatedAt, clk.Now())
	}
	if !first.StartedAt.IsZero() || !first.FinishedAt.IsZero() {
		t.Errorf("created started/finished = %v/%v, want zero", first.StartedAt, first.FinishedAt)
	}

	clk.Advance(time.Second)
	second := mustCreate(t, r, sampleJob("j2"))

	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get j1: %v", err)
	}
	if got.ID != first.ID || !got.CreatedAt.Equal(first.CreatedAt) || got.Kind != "probe" {
		t.Errorf("get j1 = %+v, want %+v", got, first)
	}

	list, err := r.List(ctx, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list = %v, want newest first [j2 j1]", ids(list))
	}

	_, err = r.Get(ctx, "missing")
	wantErr(t, err, jobrepo.ErrNotFound)
}

func ids(jobs []jobrepo.Job) []string {
	out := make([]string, len(jobs))
	for i, j := range jobs {
		out[i] = j.ID
	}
	return out
}

func TestCreateOwnsNodeIDAndRejectsDuplicate(t *testing.T) {
	r, db, _ := newRepo(t, "n_owner")
	ctx := context.Background()

	created := mustCreate(t, r, jobrepo.Job{
		ID: "j1", Kind: "probe", NodeID: "intruder",
	})
	if created.NodeID != "n_owner" {
		t.Errorf("created node_id = %q, want the repository's n_owner", created.NodeID)
	}
	var stored string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT node_id FROM jobs WHERE id = 'j1'`).Scan(&stored); err != nil {
		t.Fatalf("read node_id: %v", err)
	}
	if stored != "n_owner" {
		t.Errorf("jobs.node_id = %q, want n_owner", stored)
	}

	_, err := r.Create(ctx, sampleJob("j1"))
	wantErr(t, err, jobrepo.ErrConflict)
}

func TestClaimNextPriorityAndAttempt(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()

	auto := sampleJob("auto")
	auto.Priority = 0
	high := sampleJob("high")
	high.Priority = 2
	old := sampleJob("sched-old")
	newer := sampleJob("sched-new")

	for _, j := range []jobrepo.Job{auto, high, old, newer} {
		mustCreate(t, r, j)
		clk.Advance(time.Second)
	}

	for _, want := range []string{"high", "sched-old", "sched-new", "auto"} {
		claimed, err := r.ClaimNext(ctx)
		if err != nil {
			t.Fatalf("claim %s: %v", want, err)
		}
		if claimed.ID != want {
			t.Fatalf("claimed %s, want %s (priority desc, created asc)", claimed.ID, want)
		}
		if claimed.Status != jobrepo.StatusRunning || claimed.Attempt != 1 {
			t.Errorf("claimed %s status/attempt = %q/%d, want running/1",
				want, claimed.Status, claimed.Attempt)
		}
		if !claimed.StartedAt.Equal(clk.Now()) || !claimed.FinishedAt.IsZero() {
			t.Errorf("claimed %s timestamps = %v/%v, want now/zero",
				want, claimed.StartedAt, claimed.FinishedAt)
		}
	}

	_, err := r.ClaimNext(ctx)
	wantErr(t, err, jobrepo.ErrNoJob)
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_attempts WHERE job_id = 'high'
		AND attempt = 1 AND status = 'running' AND started_at > 0`); n != 1 {
		t.Errorf("job_attempts row for high = %d, want 1", n)
	}
}
