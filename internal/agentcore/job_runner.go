package agentcore

// P4a job runner: one worker that turns queued rows of the node job store into
// terminal ones. internal/core/jobrepo owns the state machine and the log ring;
// this file owns the loop, the kind registry and the failure policy.
//
// Decisions worth knowing before extending it:
//
//   - Single worker, no in-memory queue. ClaimNext is the queue: a crash cannot
//     lose a row, and a second process cannot claim the same job because the
//     transition is one guarded UPDATE.
//   - A kind with no executor fails its job instead of leaving it queued. P4a
//     ships the runner before the domain executors, so an unwired kind is a
//     wiring bug and the row should say so rather than sit in the queue.
//   - cancel_requested is checked before the executor runs; that is the case a
//     queued cancel produces (§10.5). An executor that runs for a while polls
//     JobContext.CancelRequested itself: the terminal write stays with the
//     owner of the child process, and the runner does not invent a status for
//     work it did not stop.
//   - A job still running when the process stops is left running. The startup
//     pass (MarkInterrupted) turns it into interrupted on the next start, which
//     is the honest state: no automatic retry, and the attempt row is closed
//     there.
//   - RuntimeMax is per job in seconds; zero means the runner default (300s).
//     Exceeding it cancels the context and finishes the row as timeout.
//   - An executor panic becomes a failed job. A bug in one domain executor must
//     not take the agent down with it.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"saopanel/internal/core/jobrepo"
)

const (
	// jobRunnerPoll is the idle wait. One second makes a queued job's latency
	// invisible to a client while a quiet node costs one query per second.
	jobRunnerPoll = time.Second
	// jobRuntimeMaxDefault applies when the row's runtime_max is 0: five
	// minutes, the runner's own default until the API publishes a per-kind one.
	jobRuntimeMaxDefault = 300 * time.Second
)

// Result is what an executor reports about a job that ran to its own end.
// ExitCode is a pointer because "exited with 0" and "never exited" are
// different facts, and the jobs column stores that difference. Message becomes
// the job's message on success; on failure the returned error is used instead,
// so a partial result cannot hide the reason.
type Result struct {
	ExitCode *int
	Message  string
}

// JobExecutor runs one claimed job. ctx is cancelled when the agent stops or
// the job exceeds its runtime limit; jc writes progress and log lines back to
// the row. Returning an error fails the job with that message; the exit code,
// if the child produced one, still comes from Result.
type JobExecutor func(ctx context.Context, jc *JobContext) (Result, error)

// JobContext is an executor's handle on the claimed row. The zero value is not
// usable: the runner builds it with the job and the repository.
type JobContext struct {
	// Job is the row as it was claimed: status running, attempt set, spec
	// verbatim. The executor parses SpecJSON itself; the runner does not
	// interpret a kind's spec.
	Job  jobrepo.Job
	repo *jobrepo.Repo
}

// Log appends one stdout line to the job log. A line over jobrepo's budget is
// truncated by the store rather than refused.
func (c *JobContext) Log(ctx context.Context, line string) error {
	return c.LogLine(ctx, "info", "stdout", line)
}

// LogLine appends one line with an explicit level and stream, for an executor
// that has stderr or a warning to record.
func (c *JobContext) LogLine(ctx context.Context, level, stream, line string) error {
	_, err := c.repo.AppendLog(ctx, c.Job.ID, level, stream, line)
	return err
}

// Progress records the percentage and the step the job is on. Both are the
// caller's values; the store does not clamp them.
func (c *JobContext) Progress(ctx context.Context, percent int, message string) error {
	return c.repo.UpdateProgress(ctx, c.Job.ID, percent, message)
}

// CancelRequested asks the store whether a cancel has been accepted since the
// job was claimed. A long executor polls this between steps and returns early;
// the runner cannot interrupt a child it does not own.
func (c *JobContext) CancelRequested(ctx context.Context) (bool, error) {
	job, err := c.repo.Get(ctx, c.Job.ID)
	if err != nil {
		return false, err
	}
	return job.CancelRequested, nil
}

// JobRunnerOptions tunes the loop. Zero values keep the defaults: a one-second
// poll and a 300-second runtime limit.
type JobRunnerOptions struct {
	// PollInterval is the idle wait between ClaimNext calls.
	PollInterval time.Duration
	// DefaultRuntimeMax is the limit for a job whose runtime_max is 0.
	DefaultRuntimeMax time.Duration
}

// JobRunner claims and executes node jobs one at a time. Register the
// executors during startup, then call Run; RunOnce exists for tests and for a
// caller that drives the loop itself.
type JobRunner struct {
	repo       *jobrepo.Repo
	log        *slog.Logger
	poll       time.Duration
	runtimeMax time.Duration

	mu        sync.RWMutex
	executors map[string]JobExecutor
}

// NewJobRunner builds a runner over the node job store. repo is required; Run
// reports a missing one instead of panicking, so a misconfigured caller gets an
// error at startup. A nil logger falls back to slog.Default.
func NewJobRunner(repo *jobrepo.Repo, logger *slog.Logger, opts JobRunnerOptions) *JobRunner {
	if logger == nil {
		logger = slog.Default()
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = jobRunnerPoll
	}
	if opts.DefaultRuntimeMax <= 0 {
		opts.DefaultRuntimeMax = jobRuntimeMaxDefault
	}
	return &JobRunner{
		repo:       repo,
		log:        logger,
		poll:       opts.PollInterval,
		runtimeMax: opts.DefaultRuntimeMax,
		executors:  map[string]JobExecutor{},
	}
}

// Register wires the executor for kind, replacing a previous one. It is startup
// wiring, but the map is guarded so a module can register while Run is live. An
// empty kind or a nil executor is a wiring bug: it is logged and ignored, so the
// job fails with "no executor for kind" instead of a nil call.
func (r *JobRunner) Register(kind string, exec JobExecutor) {
	if kind == "" || exec == nil {
		r.log.Warn("job runner: ignored executor registration", "kind", kind, "nil_executor", exec == nil)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.executors[kind] = exec
}

// Run is the single worker loop. It first settles what the previous process
// left running, then claims until ctx is done.
//
// A claim or finish error is logged and retried after the poll interval rather
// than ending the runner: the node database is shared with the API, and one
// failed write must not stop job execution for the rest of the process. A
// cancelled ctx returns nil; the runner stopping is not an error.
func (r *JobRunner) Run(ctx context.Context) error {
	if err := r.start(ctx); err != nil {
		return err
	}
	for {
		if ctx.Err() != nil {
			r.log.Info("job runner stopped")
			return nil
		}
		handled, err := r.RunOnce(ctx)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				r.log.Info("job runner stopped")
				return nil
			}
			r.log.Warn("job runner: iteration failed", "err", err)
		case handled:
			continue
		}
		if !r.wait(ctx) {
			r.log.Info("job runner stopped")
			return nil
		}
	}
}

// RunOnce claims and handles at most one job. handled is false when the queue
// was empty: jobrepo.ErrNoJob is the idle answer, not a failure.
//
// It does not run the startup pass; Run owns that once per process. Tests call
// RunOnce directly with rows they placed themselves.
func (r *JobRunner) RunOnce(ctx context.Context) (handled bool, err error) {
	if r.repo == nil {
		return false, errors.New("job runner: no job repository")
	}
	job, err := r.repo.ClaimNext(ctx)
	if errors.Is(err, jobrepo.ErrNoJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, r.runJob(ctx, job)
}

// start is the once-per-process settling pass. A count above zero is worth a
// warning: those jobs did not finish, and an operator looking at a failed
// deploy should see that the agent restarted under it.
func (r *JobRunner) start(ctx context.Context) error {
	if r.repo == nil {
		return errors.New("job runner: no job repository")
	}
	if ctx.Err() != nil {
		return nil
	}
	n, err := r.repo.MarkInterrupted(ctx)
	if err != nil {
		return fmt.Errorf("job runner: mark interrupted: %w", err)
	}
	if n > 0 {
		r.log.Warn("job runner: running jobs marked interrupted", "jobs", n)
	}
	r.log.Info("job runner started",
		"kinds", r.kinds(), "poll_interval", r.poll, "runtime_max_default", r.runtimeMax)
	return nil
}

// runJob executes one claimed row and writes its terminal state. The start line
// is written before the executor runs, so a job that crashes the process still
// has evidence of the attempt; the finish line is written only after the store
// accepted the terminal write.
func (r *JobRunner) runJob(ctx context.Context, job jobrepo.Job) error {
	r.logStart(ctx, job)
	out := r.execute(ctx, job)
	if out.leaveRunning {
		r.log.Warn("job runner: agent stopping; job left running for the startup pass",
			"job", job.ID, "kind", job.Kind)
		return nil
	}
	if err := r.repo.Finish(ctx, job.ID, out.status, out.exit, out.message); err != nil {
		r.log.Error("job runner: finish", "job", job.ID, "status", out.status, "err", err)
		return fmt.Errorf("finish job %s: %w", job.ID, err)
	}
	r.logFinish(ctx, job, out)
	return nil
}

// jobOutcome is the terminal write the runner owes the store. leaveRunning is
// set only when the agent is stopping: the next startup pass marks the row
// interrupted, so the runner must not claim a status it did not observe.
type jobOutcome struct {
	status       jobrepo.Status
	exit         *int
	message      string
	leaveRunning bool
}

// execute applies the failure policy to one job. The order matters: a cancel
// that arrived while the row was queued wins over a missing executor, and a
// missing executor wins over a timeout because no work was started.
func (r *JobRunner) execute(ctx context.Context, job jobrepo.Job) jobOutcome {
	if job.CancelRequested {
		return jobOutcome{status: jobrepo.StatusCanceled, message: "canceled before start"}
	}
	exec, ok := r.executor(job.Kind)
	if !ok {
		return jobOutcome{status: jobrepo.StatusFailed, message: "no executor for kind"}
	}
	limit := r.runtimeLimit(job)
	jobCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	res, err := runExecutor(jobCtx, exec, &JobContext{Job: job, repo: r.repo})
	switch {
	case err == nil:
		return jobOutcome{status: jobrepo.StatusSucceeded, exit: res.ExitCode, message: res.Message}
	case ctx.Err() != nil:
		return jobOutcome{leaveRunning: true}
	case jobCtx.Err() != nil:
		return jobOutcome{status: jobrepo.StatusTimeout, exit: res.ExitCode,
			message: fmt.Sprintf("timeout after %s", limit)}
	default:
		return jobOutcome{status: jobrepo.StatusFailed, exit: res.ExitCode, message: err.Error()}
	}
}

// runtimeLimit is the job's own limit when it named one, otherwise the runner
// default. runtime_max is stored in whole seconds by the API.
func (r *JobRunner) runtimeLimit(job jobrepo.Job) time.Duration {
	if job.RuntimeMax > 0 {
		return time.Duration(job.RuntimeMax) * time.Second
	}
	return r.runtimeMax
}

// runExecutor isolates one executor call. A panic is converted into an error
// with the panic value: the job fails and the agent keeps running.
func runExecutor(ctx context.Context, exec JobExecutor, jc *JobContext) (res Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("executor panic: %v", p)
		}
	}()
	return exec(ctx, jc)
}

// executor returns the registered executor for kind.
func (r *JobRunner) executor(kind string) (JobExecutor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	exec, ok := r.executors[kind]
	return exec, ok
}

// kinds is the registered kind list, sorted so the startup line is stable.
func (r *JobRunner) kinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.executors))
	for kind := range r.executors {
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}

// wait sleeps for the poll interval and reports false when ctx ended first.
func (r *JobRunner) wait(ctx context.Context) bool {
	timer := time.NewTimer(r.poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// logStart writes the attempt's opening line. A failure to append it is logged
// but not fatal: the job itself can still run, and losing one log line is not a
// reason to abandon work the caller asked for.
func (r *JobRunner) logStart(ctx context.Context, job jobrepo.Job) {
	r.log.Info("job started", "job", job.ID, "kind", job.Kind, "attempt", job.Attempt)
	r.appendJobLog(ctx, job.ID,
		fmt.Sprintf("runner started kind=%s attempt=%d", job.Kind, job.Attempt))
}

// logFinish writes the closing line with the status the store just accepted.
func (r *JobRunner) logFinish(ctx context.Context, job jobrepo.Job, out jobOutcome) {
	line := "runner finished status=" + string(out.status)
	if out.exit != nil {
		line += fmt.Sprintf(" exit=%d", *out.exit)
	}
	r.appendJobLog(ctx, job.ID, line)

	attrs := []any{"job", job.ID, "kind", job.Kind, "status", out.status}
	if out.exit != nil {
		attrs = append(attrs, "exit_code", *out.exit)
	}
	r.log.Info("job finished", attrs...)
}

// appendJobLog writes one runner-owned line (stream "runner") and never fails
// the job: the terminal write already happened, and the log is evidence, not
// the state machine.
func (r *JobRunner) appendJobLog(ctx context.Context, id, line string) {
	if _, err := r.repo.AppendLog(ctx, id, "info", "runner", line); err != nil {
		r.log.Warn("job runner: append log", "job", id, "err", err)
	}
}
