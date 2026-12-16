package jobrepo_test

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
)

// finishJob drives one job through create → claim → append → succeeded, with
// the clock moving between steps so finished_at orders the history.
func finishJob(t *testing.T, r *jobrepo.Repo, clk *fakeClock, id string) {
	t.Helper()
	ctx := context.Background()
	mustCreate(t, r, sampleJob(id))
	if _, err := r.ClaimNext(ctx); err != nil {
		t.Fatalf("claim %s: %v", id, err)
	}
	if _, err := r.AppendLog(ctx, id, "info", "stdout", "line "+id); err != nil {
		t.Fatalf("append log for %s: %v", id, err)
	}
	clk.Advance(time.Minute)
	if err := r.Finish(ctx, id, jobrepo.StatusSucceeded, intPtr(0), "ok"); err != nil {
		t.Fatalf("finish %s: %v", id, err)
	}
}

func TestRetainDeletesOldTerminalJobsWithChildren(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()

	finishJob(t, r, clk, "old1")
	clk.Advance(time.Hour)
	finishJob(t, r, clk, "old2")
	clk.Advance(time.Hour)
	finishJob(t, r, clk, "keep")
	mustCreate(t, r, sampleJob("waiting"))

	removed, err := r.Retain(ctx, 1)
	if err != nil {
		t.Fatalf("retain: %v", err)
	}
	if removed != 2 {
		t.Fatalf("retained %d jobs, want 2", removed)
	}
	for _, id := range []string{"old1", "old2"} {
		_, err = r.Get(ctx, id)
		wantErr(t, err, jobrepo.ErrNotFound)
		if n := countRows(t, db,
			`SELECT COUNT(1) FROM job_logs WHERE job_id = ?`, id); n != 0 {
			t.Errorf("%s logs = %d, want 0", id, n)
		}
		if n := countRows(t, db,
			`SELECT COUNT(1) FROM job_attempts WHERE job_id = ?`, id); n != 0 {
			t.Errorf("%s attempts = %d, want 0", id, n)
		}
	}

	kept, err := r.Get(ctx, "keep")
	if err != nil || kept.Status != jobrepo.StatusSucceeded {
		t.Fatalf("keep = %+v/%v, want the newest terminal job", kept, err)
	}
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_logs WHERE job_id = 'keep'`); n != 1 {
		t.Errorf("keep logs = %d, want its log untouched", n)
	}
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_attempts WHERE job_id = 'keep'`); n != 1 {
		t.Errorf("keep attempts = %d, want its attempt untouched", n)
	}
	if got, err := r.Get(ctx, "waiting"); err != nil || got.Status != jobrepo.StatusQueued {
		t.Errorf("waiting = %+v/%v, want an untouched queued job", got, err)
	}

	if removed, err := r.Retain(ctx, 0); err != nil || removed != 1 {
		t.Fatalf("retain keep=0 = %d/%v, want 1/nil", removed, err)
	}
	if _, err := r.Get(ctx, "waiting"); err != nil {
		t.Fatalf("queued job disappeared: %v", err)
	}
	if removed, err := r.Retain(ctx, 0); err != nil || removed != 0 {
		t.Errorf("retain on empty history = %d/%v, want 0/nil", removed, err)
	}
}

func TestRetainLeavesActiveJobs(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("running"))
	if _, err := r.ClaimNext(ctx); err != nil {
		t.Fatalf("claim: %v", err)
	}
	mustCreate(t, r, sampleJob("queued"))

	removed, err := r.Retain(ctx, 0)
	if err != nil || removed != 0 {
		t.Fatalf("retain = %d/%v, want 0/nil", removed, err)
	}
	for _, id := range []string{"running", "queued"} {
		if _, err := r.Get(ctx, id); err != nil {
			t.Errorf("%s was deleted: %v", id, err)
		}
	}
}
