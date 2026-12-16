package agentcore

// P4a job runner tests. The runner is a loop, so two tests start it on a
// goroutine and observe the row; the rest call RunOnce, which is the same code
// path without the timer.

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
)

func TestJobRunnerRunMarksInterrupted(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_restart"})
	// Claim it ourselves: this is the row a previous process left running.
	if _, err := fx.repo.ClaimNext(context.Background()); err != nil {
		t.Fatalf("claim: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- fx.runner.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	}()

	waitFor(t, "the startup pass", func() bool {
		return fx.get(t, "j_restart").Status == jobrepo.StatusInterrupted
	})
	job := fx.get(t, "j_restart")
	if job.Message != "interrupted by restart" {
		t.Fatalf("message = %q, want the repository's restart message", job.Message)
	}
	// The interrupted row is terminal, so the loop must not have retried it.
	if job.Attempt != 1 {
		t.Fatalf("attempt = %d, want the one claim that died", job.Attempt)
	}
}

func TestJobRunnerRunOnceEmptyQueue(t *testing.T) {
	fx := newRunnerFixture(t)
	handled, err := fx.runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if handled {
		t.Fatal("empty queue reported a handled job")
	}
}

func TestJobRunnerExecutesSuccess(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_ok", Kind: "probe"})

	var gotID string
	fx.runner.Register("probe", func(ctx context.Context, jc *JobContext) (Result, error) {
		gotID = jc.Job.ID
		if err := jc.Progress(ctx, 40, "copying"); err != nil {
			return Result{}, err
		}
		if err := jc.Log(ctx, "hello from executor"); err != nil {
			return Result{}, err
		}
		canceled, err := jc.CancelRequested(ctx)
		if err != nil {
			return Result{}, err
		}
		if canceled {
			return Result{}, errors.New("cancel flag was set on a fresh job")
		}
		return Result{ExitCode: jobIntPtr(0), Message: "ok"}, nil
	})

	if !fx.runOnce(t) {
		t.Fatal("RunOnce handled no job")
	}
	job := fx.get(t, "j_ok")
	wantJobStatus(t, job, jobrepo.StatusSucceeded)
	if gotID != "j_ok" {
		t.Fatalf("executor saw job %q, want j_ok", gotID)
	}
	if job.ExitCode == nil || *job.ExitCode != 0 {
		t.Fatalf("exit_code = %v, want 0", job.ExitCode)
	}
	if job.Message != "ok" || job.Progress != 40 {
		t.Fatalf("result = message %q progress %d, want ok/40", job.Message, job.Progress)
	}
	if job.Attempt != 1 || job.StartedAt.IsZero() || job.FinishedAt.IsZero() {
		t.Fatalf("attempt/stamps = %d/%v/%v", job.Attempt, job.StartedAt, job.FinishedAt)
	}
	wantJobLog(t, fx.logText(t, "j_ok"),
		"runner started kind=probe attempt=1",
		"hello from executor",
		"runner finished status=succeeded exit=0")
}

func TestJobRunnerExecutesFailure(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_fail", Kind: "probe"})
	fx.runner.Register("probe", func(context.Context, *JobContext) (Result, error) {
		return Result{ExitCode: jobIntPtr(7), Message: "partial output"}, errors.New("boom")
	})

	fx.runOnce(t)
	job := fx.get(t, "j_fail")
	wantJobStatus(t, job, jobrepo.StatusFailed)
	if job.ExitCode == nil || *job.ExitCode != 7 {
		t.Fatalf("exit_code = %v, want 7 from Result", job.ExitCode)
	}
	// The error is the failure reason; a partial Result.Message does not hide it.
	if job.Message != "boom" {
		t.Fatalf("message = %q, want boom", job.Message)
	}
	wantJobLog(t, fx.logText(t, "j_fail"), "runner finished status=failed exit=7")
}

func TestJobRunnerUnknownKind(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_ghost", Kind: "ghost"})

	fx.runOnce(t)
	job := fx.get(t, "j_ghost")
	wantJobStatus(t, job, jobrepo.StatusFailed)
	if job.Message != "no executor for kind" {
		t.Fatalf("message = %q, want no executor for kind", job.Message)
	}
	if job.ExitCode != nil {
		t.Fatalf("exit_code = %v, want nil: no child ran", job.ExitCode)
	}
	wantJobLog(t, fx.logText(t, "j_ghost"), "runner finished status=failed")
}

func TestJobRunnerCanceledBeforeStart(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_cancel", Kind: "probe"})
	if err := fx.repo.RequestCancel(context.Background(), "j_cancel"); err != nil {
		t.Fatalf("request cancel: %v", err)
	}
	var calls atomic.Int32
	fx.runner.Register("probe", func(context.Context, *JobContext) (Result, error) {
		calls.Add(1)
		return Result{}, nil
	})

	fx.runOnce(t)
	if calls.Load() != 0 {
		t.Fatalf("executor ran %d times for a canceled job", calls.Load())
	}
	job := fx.get(t, "j_cancel")
	wantJobStatus(t, job, jobrepo.StatusCanceled)
	if job.Message != "canceled before start" || job.ExitCode != nil {
		t.Fatalf("canceled row = message %q exit %v", job.Message, job.ExitCode)
	}
	wantJobLog(t, fx.logText(t, "j_cancel"),
		"runner started", "runner finished status=canceled")
}

func TestJobRunnerTimeout(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.runner = fx.newRunner(JobRunnerOptions{DefaultRuntimeMax: 40 * time.Millisecond})
	fx.create(t, jobrepo.Job{ID: "j_slow", Kind: "probe"})
	fx.runner.Register("probe", func(ctx context.Context, _ *JobContext) (Result, error) {
		<-ctx.Done()
		return Result{}, ctx.Err()
	})

	start := time.Now()
	fx.runOnce(t)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v, want the 40ms limit", elapsed)
	}
	job := fx.get(t, "j_slow")
	wantJobStatus(t, job, jobrepo.StatusTimeout)
	if !strings.Contains(job.Message, "timeout after 40ms") {
		t.Fatalf("message = %q, want the limit named", job.Message)
	}
	wantJobLog(t, fx.logText(t, "j_slow"), "runner finished status=timeout")
}

func TestJobRunnerRuntimeLimit(t *testing.T) {
	fx := newRunnerFixture(t)
	cases := []struct {
		name       string
		runtimeMax int
		want       time.Duration
	}{
		{"row default falls back to the runner", 0, 2 * time.Second},
		{"row limit wins", 7, 7 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := fx.runner.runtimeLimit(jobrepo.Job{RuntimeMax: c.runtimeMax}); got != c.want {
				t.Fatalf("runtimeLimit(%d) = %v, want %v", c.runtimeMax, got, c.want)
			}
		})
	}
	// Zero options keep the documented defaults, including the 300s runtime max.
	bare := NewJobRunner(fx.repo, nil, JobRunnerOptions{})
	if bare.poll != jobRunnerPoll {
		t.Fatalf("default poll = %v, want %v", bare.poll, jobRunnerPoll)
	}
	if got := bare.runtimeLimit(jobrepo.Job{}); got != jobRuntimeMaxDefault {
		t.Fatalf("default runtime max = %v, want %v", got, jobRuntimeMaxDefault)
	}
}

func TestJobRunnerRunExecutesQueuedJob(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.runner.Register("probe", func(context.Context, *JobContext) (Result, error) {
		return Result{ExitCode: jobIntPtr(0)}, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- fx.runner.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	}()

	waitFor(t, "the runner loop", func() bool {
		return strings.Contains(fx.logs.String(), "job runner started")
	})
	// A job created after the loop started proves ClaimNext is re-read each
	// pass rather than a queue snapshot taken at startup.
	fx.create(t, jobrepo.Job{ID: "j_late", Kind: "probe"})
	waitFor(t, "the late job to finish", func() bool {
		return fx.get(t, "j_late").Status == jobrepo.StatusSucceeded
	})
}

func TestJobRunnerExecutorPanic(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_panic", Kind: "probe"})
	fx.runner.Register("probe", func(context.Context, *JobContext) (Result, error) {
		panic("kaboom")
	})

	fx.runOnce(t)
	job := fx.get(t, "j_panic")
	wantJobStatus(t, job, jobrepo.StatusFailed)
	if !strings.Contains(job.Message, "executor panic: kaboom") {
		t.Fatalf("message = %q, want the panic value", job.Message)
	}
	wantJobLog(t, fx.logText(t, "j_panic"), "runner finished status=failed")
}

func TestJobRunnerShutdownLeavesJobRunning(t *testing.T) {
	fx := newRunnerFixture(t)
	started := make(chan struct{})
	fx.runner.Register("probe", func(ctx context.Context, _ *JobContext) (Result, error) {
		close(started)
		<-ctx.Done()
		return Result{}, ctx.Err()
	})
	fx.create(t, jobrepo.Job{ID: "j_shutdown", Kind: "probe"})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		handled, err := fx.runner.RunOnce(ctx)
		if err != nil {
			t.Errorf("run once: %v", err)
		}
		if !handled {
			t.Error("RunOnce handled no job")
		}
	}()
	<-started
	cancel()
	<-done

	// A stopped agent must not claim a status it did not observe; the startup
	// pass turns this row interrupted on the next start.
	wantJobStatus(t, fx.get(t, "j_shutdown"), jobrepo.StatusRunning)
	if text := fx.logText(t, "j_shutdown"); strings.Contains(text, "runner finished") {
		t.Fatalf("log %q claims a finish the store does not have", text)
	}
}

func TestJobContextCancelRequested(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_poll", Kind: "probe"})
	job, err := fx.repo.ClaimNext(context.Background())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	jc := &JobContext{Job: job, repo: fx.repo}
	ctx := context.Background()

	canceled, err := jc.CancelRequested(ctx)
	if err != nil || canceled {
		t.Fatalf("fresh claim = %v/%v, want false/nil", canceled, err)
	}
	if err := fx.repo.RequestCancel(ctx, job.ID); err != nil {
		t.Fatalf("request cancel: %v", err)
	}
	canceled, err = jc.CancelRequested(ctx)
	if err != nil || !canceled {
		t.Fatalf("after RequestCancel = %v/%v, want true/nil", canceled, err)
	}
}
