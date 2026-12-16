package jobrepo_test

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
)

func TestProgressAndCancel(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))
	if _, err := r.ClaimNext(ctx); err != nil {
		t.Fatalf("claim: %v", err)
	}

	clk.Advance(10 * time.Second)
	if err := r.UpdateProgress(ctx, "j1", 40, "copying files"); err != nil {
		t.Fatalf("update progress: %v", err)
	}
	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Progress != 40 || got.Message != "copying files" || got.Status != jobrepo.StatusRunning {
		t.Errorf("after progress = %+v, want running/40/'copying files'", got)
	}

	if err := r.RequestCancel(ctx, "j1"); err != nil {
		t.Fatalf("request cancel: %v", err)
	}
	got, err = r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get after cancel: %v", err)
	}
	if !got.CancelRequested || got.Status != jobrepo.StatusRunning {
		t.Errorf("after cancel = %+v, want running with cancel_requested", got)
	}

	wantErr(t, r.UpdateProgress(ctx, "missing", 1, ""), jobrepo.ErrNotFound)
	wantErr(t, r.RequestCancel(ctx, "missing"), jobrepo.ErrNotFound)
}

func TestFinishWritesTerminalStateAndAttempt(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))
	if _, err := r.ClaimNext(ctx); err != nil {
		t.Fatalf("claim: %v", err)
	}

	clk.Advance(30 * time.Second)
	if err := r.Finish(ctx, "j1", jobrepo.StatusSucceeded, intPtr(0), "done"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != jobrepo.StatusSucceeded || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Errorf("finished status/exit = %q/%v, want succeeded/0", got.Status, got.ExitCode)
	}
	if got.Message != "done" || !got.FinishedAt.Equal(clk.Now()) {
		t.Errorf("finished message/at = %q/%v, want done/%v", got.Message, got.FinishedAt, clk.Now())
	}
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_attempts
		WHERE job_id = 'j1' AND attempt = 1 AND status = 'succeeded'
		  AND exit_code = 0 AND message = 'done' AND finished_at > 0`); n != 1 {
		t.Errorf("closed job_attempts row = %d, want 1", n)
	}

	// A second finish and any further mutation of a terminal job are conflicts.
	wantErr(t, r.Finish(ctx, "j1", jobrepo.StatusFailed, intPtr(1), "again"), jobrepo.ErrConflict)
	wantErr(t, r.UpdateProgress(ctx, "j1", 90, "late"), jobrepo.ErrConflict)
	wantErr(t, r.RequestCancel(ctx, "j1"), jobrepo.ErrConflict)
	wantErr(t, r.Finish(ctx, "missing", jobrepo.StatusFailed, nil, ""), jobrepo.ErrNotFound)
}

func TestFinishRejectsNonTerminalStatus(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))
	if _, err := r.ClaimNext(ctx); err != nil {
		t.Fatalf("claim: %v", err)
	}
	wantErr(t, r.Finish(ctx, "j1", jobrepo.StatusRunning, nil, ""), jobrepo.ErrConflict)
}

func TestMarkInterruptedAtStartup(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	for _, id := range []string{"a", "b", "queued"} {
		mustCreate(t, r, sampleJob(id))
	}
	for _, id := range []string{"a", "b"} {
		if _, err := r.ClaimNext(ctx); err != nil {
			t.Fatalf("claim %s: %v", id, err)
		}
		clk.Advance(time.Second)
	}

	clk.Advance(time.Minute)
	n, err := r.MarkInterrupted(ctx)
	if err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}
	if n != 2 {
		t.Fatalf("marked %d jobs, want 2", n)
	}
	for _, id := range []string{"a", "b"} {
		got, err := r.Get(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.Status != jobrepo.StatusInterrupted || !got.FinishedAt.Equal(clk.Now()) {
			t.Errorf("%s = %q/%v, want interrupted at %v",
				id, got.Status, got.FinishedAt, clk.Now())
		}
	}
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_attempts
		WHERE status = 'interrupted' AND finished_at > 0`); n != 2 {
		t.Errorf("interrupted attempts = %d, want 2", n)
	}
	if got, err := r.Get(ctx, "queued"); err != nil || got.Status != jobrepo.StatusQueued {
		t.Errorf("queued job = %+v/%v, want queued and untouched", got, err)
	}

	// Running the startup pass twice must not move anything the second time.
	if n, err := r.MarkInterrupted(ctx); err != nil || n != 0 {
		t.Errorf("second MarkInterrupted = %d/%v, want 0/nil", n, err)
	}
}
