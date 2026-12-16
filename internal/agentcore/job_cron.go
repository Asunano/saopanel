package agentcore

// P4c-4: the executor half of the cron_run node jobs. cron_scheduler.go queues
// one row per due window and api_cron_write.go queues one per manual POST /run;
// this file turns either row back into the protocol.JobRun the scope child
// already knows how to execute.
//
// Decisions worth knowing before extending it:
//
//   - The spec is a snapshot taken when the window fired. cronJobSpec carries
//     task_id, type, command, params, run_as and timeout, so a run executes what
//     was scheduled even if the row changed since.
//   - One exception: a manual run queued by api_cron_write.go carries no
//     spec_json. An empty spec falls back to the task row the job targets.
//     Invalid JSON is never repaired; it fails the job with the parse error.
//   - A shell task is split once, here, and travels as an argv. A typed task
//     travels as protocol.CronTask with its type set again from the spec, and
//     the child refuses a typed run that also carries an argv.
//   - last_status is written after the run, not before: it says how the run
//     ended. A failed write-back is logged and does not turn a successful run
//     into a failed job, because the run itself is the fact the caller asked
//     for.
//   - Frames are drained on a goroutine with a buffered channel. runScopedJob's
//     relay blocks when it sends, so waiting for the run in the same goroutine
//     that drains it would deadlock on itself.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/store"
	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

// cronFrameBuffer is the backlog between the scope relay and the drain. The
// relay blocks until a frame is taken, so a few dozen slots keep the child
// moving while a database write is in flight.
const cronFrameBuffer = 64

// RegisterCronExecutors wires the cron_run kind onto runner. Call it after
// NewJobRunner and before Run.
//
// Registration is unconditional. A missing task store or agent is a wiring bug
// and is logged; the job then fails with this executor's message instead of the
// runner's "no executor for kind", which is the difference between "the cron
// half was not started" and "the cron half started without its dependencies".
func RegisterCronExecutors(a *Agent, r *JobRunner, tasks *cronrepo.Repo, db *store.DB) {
	if r == nil {
		return
	}
	warn := func(msg string) {
		if r.log != nil {
			r.log.Warn(msg)
		}
	}
	if tasks == nil {
		warn("cron executor registered without a task store; last runs will not be recorded")
	}
	if a == nil {
		warn("cron executor registered without an agent; cron_run jobs will fail")
	}
	r.Register(string(KindCronRun), cronExecutorWithBackup(a, tasks,
		cronDatabaseBackupFor(a, db), nil))
}

// cronScope is the part of *Agent the executor uses. It is a field of
// cronExecutorWith so a test can run the write-back without a systemd scope.
type cronScope func(context.Context, chan<- protocol.Frame, protocol.JobRun) protocol.JobResult

// cronExecutor builds the JobExecutor for cron_run.
func cronExecutor(a *Agent, tasks *cronrepo.Repo) JobExecutor {
	return cronExecutorWith(a, tasks, nil)
}

// cronExecutorWith is cronExecutor with an explicit scope runner. A nil scope
// means the agent's own runScopedJob, which is the only path in production.
func cronExecutorWith(a *Agent, tasks *cronrepo.Repo, scope cronScope) JobExecutor {
	return cronExecutorWithBackup(a, tasks, nil, scope)
}

// cronExecutorWithBackup adds the typed database-backup half. That task is not a
// shell/child scope: it creates a catalogue row and runs the database dump
// executor, so it needs the registry and the same scope runner.
func cronExecutorWithBackup(a *Agent, tasks *cronrepo.Repo, backups *databaseCronBackup,
	scope cronScope) JobExecutor {
	if scope == nil && a != nil {
		scope = a.runScopedJob
	}
	return func(ctx context.Context, jc *JobContext) (Result, error) {
		if jc == nil {
			return Result{}, errors.New("cron: no job context")
		}
		run, err := cronRunFor(ctx, jc.Job, tasks)
		if err != nil {
			return Result{}, err
		}
		if scope == nil {
			return Result{}, errors.New("cron: no agent to run the job")
		}
		var res protocol.JobResult
		if run.Cron != nil && cronpkg.TaskType(run.Cron.Type) == cronpkg.TypeDatabaseBackup {
			if backups == nil {
				res = protocol.JobResult{ID: run.ID, Code: "cron_database_unavailable",
					Msg: "cron: the database backup task needs a database registry"}
			} else {
				backups.dumper.run = scope
				res = backups.run(ctx, jc, *run.Cron)
			}
		} else {
			res = runCronScope(ctx, scope, jc, run)
		}
		recordCronRun(ctx, tasks, run.Target, jc.Job.ID, cronStatus(res), cronLogger(a))
		if res.OK {
			return Result{ExitCode: res.ExitCode, Message: res.Msg}, nil
		}
		return Result{ExitCode: res.ExitCode}, errors.New(cronFailure(res))
	}
}

// runCronScope runs the scope and drains its frames until the relay is done.
// The channel is closed only after the run returned, so the drain sees every
// frame the child produced before the terminal result.
func runCronScope(ctx context.Context, scope cronScope, jc *JobContext, run protocol.JobRun) protocol.JobResult {
	out := make(chan protocol.Frame, cronFrameBuffer)
	done := rt.Go("agent.job.cron."+run.ID, func(context.Context) { drainCronFrames(ctx, jc, out) })
	// The deferred close also runs when the scope panics: the drain must not
	// outlive the run it was reading, even though the panic then goes on to the
	// runner's recover.
	defer func() {
		close(out)
		<-done
	}()
	return scope(ctx, out, run)
}

// drainCronFrames writes progress and log frames back to the row and ignores
// the rest: the result comes from runScopedJob's return value. Store errors are
// dropped on purpose; the log is evidence, not the state machine.
func drainCronFrames(ctx context.Context, jc *JobContext, out <-chan protocol.Frame) {
	for f := range out {
		switch f.Type {
		case protocol.TypeJobProgress:
			if f.JobProgress != nil {
				_ = jc.Progress(ctx, f.JobProgress.Percent, f.JobProgress.Message)
			}
		case protocol.TypeJobLog:
			if f.JobLog != nil && f.JobLog.Line != "" {
				level, stream := f.JobLog.Level, f.JobLog.Stream
				if level == "" {
					level = "info"
				}
				if stream == "" {
					stream = "stdout"
				}
				_ = jc.LogLine(ctx, level, stream, f.JobLog.Line)
			}
		}
	}
}

// cronStatus is the task-row vocabulary for a finished run. The run either
// reported success or it did not; a timeout is recorded as failed because the
// row has no timeout status and the job row keeps the detail.
func cronStatus(res protocol.JobResult) string {
	if res.OK {
		return cronStatusSucceeded
	}
	return cronStatusFailed
}

// cronFailure is the message a failed run returns. The child's own message wins;
// a bare code is still better than an empty error.
func cronFailure(res protocol.JobResult) string {
	if res.Msg != "" {
		return res.Msg
	}
	if res.Code != "" {
		return "cron run failed (" + res.Code + ")"
	}
	return "cron run failed"
}

// recordCronRun writes how the run ended. An unknown task (deleted while the
// run was going) or a missing store is logged, never fatal.
func recordCronRun(ctx context.Context, tasks *cronrepo.Repo, taskID, jobID, status string, logger *slog.Logger) {
	if tasks == nil || taskID == "" {
		return
	}
	if err := tasks.SetLastRun(ctx, taskID, time.Now(), status, jobID); err != nil {
		logger.Warn("cron run write-back", "task", taskID, "job", jobID, "status", status, "err", err)
	}
}

// cronLogger is the agent's logger when there is one; the write-back happens
// after a test's fake scope too, where there is no agent.
func cronLogger(a *Agent) *slog.Logger {
	if a != nil && a.log != nil {
		return a.log
	}
	return slog.Default()
}

// cronRunFor turns one claimed row into the scope run. The spec is the row's
// own JSON; an empty one is the manual-run shape, which is rebuilt from the
// task it targets.
func cronRunFor(ctx context.Context, job jobrepo.Job, tasks *cronrepo.Repo) (protocol.JobRun, error) {
	spec, err := cronSpecFor(ctx, job, tasks)
	if err != nil {
		return protocol.JobRun{}, err
	}
	return cronRunFromSpec(job, spec)
}

// cronSpecFor reads the snapshot. Empty input falls back to the task row;
// anything else must parse, so a corrupt spec fails instead of silently running
// a different definition.
func cronSpecFor(ctx context.Context, job jobrepo.Job, tasks *cronrepo.Repo) (cronJobSpec, error) {
	raw := strings.TrimSpace(job.SpecJSON)
	if raw == "" {
		return cronSpecFromTask(ctx, job, tasks)
	}
	var spec cronJobSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return cronJobSpec{}, fmt.Errorf("cron: parse job spec: %w", err)
	}
	spec.TaskID = strings.TrimSpace(spec.TaskID)
	spec.Type = strings.TrimSpace(spec.Type)
	if raw == "{}" && job.Target != "" {
		// jobrepo stores exactly "{}" for a row created without a spec, which
		// is the shape api_cron_write.go's manual run leaves. Any other spec is
		// validated as written: only the row with no identity at all falls back,
		// so a corrupt spec cannot silently run a different definition.
		return cronSpecFromTask(ctx, job, tasks)
	}
	if err := validateCronJobSpec(spec); err != nil {
		return cronJobSpec{}, err
	}
	return spec, nil
}

// cronSpecFromTask rebuilds the snapshot for a manual run queued without one.
// The row is the same source the scheduler snapshots, so both paths run the
// same definition.
func cronSpecFromTask(ctx context.Context, job jobrepo.Job, tasks *cronrepo.Repo) (cronJobSpec, error) {
	if tasks == nil || job.Target == "" {
		return cronJobSpec{}, errors.New("cron: job spec is empty")
	}
	task, err := tasks.Get(ctx, job.Target)
	if err != nil {
		return cronJobSpec{}, fmt.Errorf("cron: job spec is empty and task %s: %w", job.Target, err)
	}
	spec := cronJobSpecFor(task)
	spec.Type = strings.TrimSpace(spec.Type)
	if err := validateCronJobSpec(spec); err != nil {
		return cronJobSpec{}, err
	}
	return spec, nil
}

// validateCronJobSpec checks the two fields every run needs. The type is
// checked against the closed set the child understands, so an unknown one fails
// here rather than after a directory and a process were created.
func validateCronJobSpec(spec cronJobSpec) error {
	if spec.TaskID == "" {
		return errors.New("cron: job spec has no task_id")
	}
	if spec.Type == "" {
		return errors.New("cron: job spec has no type")
	}
	switch cronpkg.TaskType(spec.Type) {
	case cronpkg.TypeShell, cronpkg.TypeBackup, cronpkg.TypeURL, cronpkg.TypeLog,
		cronpkg.TypeDatabaseBackup:
		return nil
	default:
		return fmt.Errorf("cron: unknown task type %q", spec.Type)
	}
}

// cronRunFromSpec maps the snapshot onto the wire. A shell task carries an argv
// and no Cron payload; every other type carries the typed payload and no argv.
func cronRunFromSpec(job jobrepo.Job, spec cronJobSpec) (protocol.JobRun, error) {
	run := protocol.JobRun{
		ID: job.ID, Kind: string(KindCronRun), Target: spec.TaskID,
		RunAs: spec.RunAs, RuntimeMaxSec: spec.TimeoutSec,
	}
	if cronpkg.TaskType(spec.Type) == cronpkg.TypeShell {
		argv, err := splitCronCommand(spec.Command)
		if err != nil {
			return protocol.JobRun{}, fmt.Errorf("cron: split command: %w", err)
		}
		if len(argv) == 0 {
			return protocol.JobRun{}, errors.New("cron: shell task has an empty command")
		}
		run.Command = argv
		return run, nil
	}
	var task protocol.CronTask
	if err := json.Unmarshal(spec.Params, &task); err != nil {
		return protocol.JobRun{}, fmt.Errorf("cron: parse %s params: %w", spec.Type, err)
	}
	task.Type = spec.Type
	run.Cron = &task
	return run, nil
}

// errCronBadCommand is an argv that cannot be split: an unterminated quote or a
// trailing backslash.
var errCronBadCommand = errors.New("command has an unterminated quote")

// splitCronCommand turns a shell task's stored command into an argv. The panel
// ticker it originally mirrored was deleted with the legacy cron module
// (P7-3/P7-5), and P4c-2 kept the agent's cron half free of the panel job queue
// and cron store. Keeping the rules here means one small function rather than a
// panel dependency in the agent.
//
// Double and single quotes group, a backslash escapes the next character
// outside single quotes, and everything else is whitespace-separated. A shell
// metacharacter is therefore literal data, which is the point.
func splitCronCommand(cmd string) ([]string, error) {
	var (
		out     []string
		cur     strings.Builder
		started bool
		quote   rune // 0, '\'' or '"'
		escaped bool
	)
	flush := func() {
		if started {
			out = append(out, cur.String())
			cur.Reset()
			started = false
		}
	}
	for _, r := range cmd {
		switch {
		case escaped:
			cur.WriteRune(r)
			started = true
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
			started = true
		case quote != 0:
			if r == quote {
				quote = 0
				started = true
				continue
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			started = true
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, errCronBadCommand
	}
	flush()
	return out, nil
}
