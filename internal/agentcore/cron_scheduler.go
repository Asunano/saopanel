package agentcore

// P4c-4: the agent's own cron scheduler. The node database holds the task
// definitions (cronrepo, migration 0008); this file is the clock that turns a
// due row into a `cron_run` node job, and the only writer of next_run_at.
//
// Decisions worth knowing before extending it:
//
//   - One scheduler per agent. Two would create two jobs for one window, and no
//     unique index stops that. cmd/agent starts exactly one, from Run.
//   - The tick is 30s and reads cronrepo.Due(now, 50). Due returns enabled
//     internal rows with next_run_at > 0, so a disabled task, a system task (the
//     host's crond owns it) and an unscheduled @reboot row can never fire here.
//   - next_run_at is recomputed from the expression with cron.Parse(expr).Next
//     before anything is queued. A row whose expression does not parse is
//     recorded as invalid_expr and left unscheduled: retrying a definition the
//     parser rejects every 30 seconds would only fill last_run_at.
//   - catch_up=false means a window that is more than a minute late is recorded
//     as missed, not replayed. A catch-up storm after an outage is worse than a
//     hole in the history; catch_up=true opts into the replay.
//   - overlap=skip drops the tick while a cron_run for the same task is queued
//     or running. The check and the insert are serialized by lockCronRun, the
//     same per-task mutex the manual POST /run handler takes, so a click and a
//     tick cannot both observe "free" and queue two jobs.
//   - @reboot runs once per boot, not once per agent start: the kernel's boot id
//     is compared with each row's last_boot_id (MarkBoot). A platform without
//     /proc/sys/kernel/random/boot_id degrades to once per start, which is the
//     old behaviour rather than no behaviour.
//   - A failed job insert leaves next_run_at alone, so the task is still due on
//     the next tick. Advancing the schedule for work that never queued would
//     silently lose the window.
//   - last_* and next_run_at writes are background writes: cronrepo does not
//     move resource_version or updated_at for them, so a client's ETag survives
//     every tick.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	cronpkg "saopanel/internal/cron"
)

const (
	// cronTickEvery is how often the scheduler looks at the clock. A task can
	// fire up to this late; a smaller value costs a query per tick and buys
	// punctuality nobody can see on a one-minute task.
	cronTickEvery = 30 * time.Second
	// cronDueLimit caps one tick at the repository's page size. More than fifty
	// tasks due in the same 30 seconds is an outage, and the next tick continues
	// where this one stopped.
	cronDueLimit = 50
	// cronMissedAfter is how late a run may start and still count as its window.
	// Anything later is a missed window unless catch_up asked for the replay.
	cronMissedAfter = time.Minute
	// cronBootPath is the kernel's per-boot identifier. A panel/agent restart is
	// not a boot, which is what makes @reboot mean once per boot.
	cronBootPath = "/proc/sys/kernel/random/boot_id"
	// cronNoBootKey stands in for a boot id the platform does not provide. Boot
	// ids are UUID text, so a NUL byte can never be one; the sentinel therefore
	// matches every @reboot row and, because MarkBoot is skipped, each start runs
	// them once.
	cronNoBootKey = "\x00no-boot-id"
)

// The last_status vocabulary the scheduler and the executor write. cronrepo
// stores the value verbatim, so these names are also what the API returns.
const (
	// cronStatusQueued is a window whose job was created.
	cronStatusQueued = "queued"
	// cronStatusMissed is a window that came and went while the agent could not
	// run it (catch_up=false).
	cronStatusMissed = "missed"
	// cronStatusSkippedOverlap is a tick dropped because the previous run is
	// still queued or running (overlap=skip).
	cronStatusSkippedOverlap = "skipped_overlap"
	// cronStatusInvalidExpr is a definition the parser rejects. The row is left
	// unscheduled instead of being retried every tick.
	cronStatusInvalidExpr = "invalid_expr"
	// cronStatusNoNext is a valid expression that has no next fire time (an
	// @reboot row on the clock, or a date more than five years out). It is
	// unscheduled for the same reason as invalid_expr.
	cronStatusNoNext = "no_next"
	// cronStatusSucceeded and cronStatusFailed are the executor's write-back of
	// how the run itself ended.
	cronStatusSucceeded = "succeeded"
	cronStatusFailed    = "failed"
)

// cronTaskStore is the part of the scheduled-task repository the scheduler
// reads and writes. *cronrepo.Repo satisfies it.
type cronTaskStore interface {
	Due(ctx context.Context, now time.Time, limit int) ([]cronrepo.Task, error)
	ListDueBoot(ctx context.Context, bootID string) ([]cronrepo.Task, error)
	SetNext(ctx context.Context, id string, next time.Time) error
	MarkRun(ctx context.Context, id, status, jobID string, at, next time.Time) error
	MarkBoot(ctx context.Context, id, bootID string, at time.Time) error
}

// cronJobStore is the part of the node job repository the scheduler queues
// into. *jobrepo.Repo satisfies it.
type cronJobStore interface {
	Create(ctx context.Context, j jobrepo.Job) (jobrepo.Job, error)
	ActiveForTarget(ctx context.Context, kind, target string) (jobrepo.Job, bool, error)
}

// CronScheduler turns due scheduled tasks into cron_run node jobs. Build it
// with NewCronScheduler, then call Run; Tick and RunReboot exist for a caller
// that drives the clock itself.
type CronScheduler struct {
	tasks cronTaskStore
	jobs  cronJobStore
	log   *slog.Logger
	now   func() time.Time
	// readBoot reads the kernel's boot id. It is a field so a test can describe
	// two boots without rebooting anything.
	readBoot func() (string, error)
}

// NewCronScheduler builds a scheduler over the two node repositories. A nil
// logger falls back to slog.Default, a nil clock to time.Now and a nil readBoot
// to the real /proc file. Run reports a missing repository instead of
// panicking, so a misconfigured caller sees the wiring bug at startup.
func NewCronScheduler(tasks cronTaskStore, jobs cronJobStore, logger *slog.Logger,
	now func() time.Time, readBoot func() (string, error)) *CronScheduler {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &CronScheduler{tasks: tasks, jobs: jobs, log: logger, now: now, readBoot: readBoot}
}

// RunReboot runs the enabled @reboot tasks that have not run on this boot yet.
// A panel/agent restart is not a boot: the kernel's boot id is what tells them
// apart, so the same boot never reruns a task and a new boot does.
//
// The boot id is compared against each row's last_boot_id and recorded with
// MarkBoot only after the run was queued; a crash between the two reruns the
// task on the next start, which is the safe side of that trade. A platform
// without a boot id falls back to once per agent start.
func (s *CronScheduler) RunReboot(ctx context.Context) {
	if s.tasks == nil || s.jobs == nil {
		s.log.Error("cron scheduler: no store configured")
		return
	}
	boot := s.bootID()
	key := boot
	if key == "" {
		key = cronNoBootKey
	}
	due, err := s.tasks.ListDueBoot(ctx, key)
	if err != nil {
		s.log.Warn("cron reboot list", "err", err)
		return
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		s.fireReboot(ctx, t)
		if boot == "" {
			continue
		}
		if err := s.tasks.MarkBoot(ctx, t.ID, boot, s.now()); err != nil {
			s.log.Warn("cron reboot mark", "task", t.ID, "err", err)
		}
	}
}

// bootID reads the kernel's boot identifier. An empty answer means the platform
// has none, and then @reboot degrades to "once per agent start".
func (s *CronScheduler) bootID() string {
	read := s.readBoot
	if read == nil {
		read = readCronBootID
	}
	raw, err := read()
	if err != nil {
		s.log.Warn("cron boot id", "err", err)
		return ""
	}
	return strings.TrimSpace(raw)
}

// readCronBootID is the real one.
func readCronBootID() (string, error) {
	raw, err := os.ReadFile(cronBootPath)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Run ticks until ctx is cancelled. The @reboot pass runs once at start, before
// the first tick: it is not a clock event and must not wait 30 seconds for one.
func (s *CronScheduler) Run(ctx context.Context) {
	if s.tasks == nil || s.jobs == nil {
		s.log.Error("cron scheduler: no store configured")
		return
	}
	s.RunReboot(ctx)
	s.log.Info("cron scheduler started", "tick", cronTickEvery, "due_limit", cronDueLimit)
	ticker := time.NewTicker(cronTickEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.log.Info("cron scheduler stopped")
			return
		case <-ticker.C:
			if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("cron tick", "err", err)
			}
		}
	}
}

// Tick runs everything that is due right now. It is exported so a test can
// drive the clock instead of waiting for it, and so a caller can run one sweep
// without the loop.
func (s *CronScheduler) Tick(ctx context.Context) error {
	if s.tasks == nil || s.jobs == nil {
		return fmt.Errorf("cron scheduler: no store configured")
	}
	now := s.now()
	due, err := s.tasks.Due(ctx, now, cronDueLimit)
	if err != nil {
		return err
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return nil
		}
		s.fire(ctx, t, now)
	}
	return nil
}

// fire handles one due row: parse, compute the next window, apply catch_up and
// the overlap policy, then queue the job and record both facts.
func (s *CronScheduler) fire(ctx context.Context, t cronrepo.Task, now time.Time) {
	next, ok := s.nextFire(ctx, t, now)
	if !ok {
		return
	}
	if !t.CatchUp && !t.NextRunAt.IsZero() && now.Sub(t.NextRunAt) > cronMissedAfter {
		// The window is gone. Record it and move the schedule on; replaying it
		// here would put catch-up behaviour behind a flag that did not ask.
		s.log.Info("cron.missed", "task", t.ID, "due_at", t.NextRunAt, "late", now.Sub(t.NextRunAt))
		s.record(ctx, t.ID, cronStatusMissed, "", next, now)
		return
	}
	// The lock serializes the busy check with the insert, against the manual
	// POST /run handler that takes the same per-task mutex.
	unlock := lockCronRun(t.ID)
	defer unlock()
	if !s.notBusy(ctx, t, next, now) {
		return
	}
	job, err := s.queue(ctx, t)
	if err != nil {
		// The row stays due: the next tick retries rather than losing the window.
		s.log.Warn("cron queue", "task", t.ID, "err", err)
		return
	}
	s.log.Info("cron.queued", "task", t.ID, "job", job.ID)
	if err := s.tasks.SetNext(ctx, t.ID, next); err != nil {
		// MarkRun below writes next_run_at too, so this failure is noise unless
		// that write also fails.
		s.log.Warn("cron set next", "task", t.ID, "err", err)
	}
	s.record(ctx, t.ID, cronStatusQueued, job.ID, next, now)
}

// fireReboot handles one @reboot row. There is no next fire time and no missed
// window: the boot is the event. The overlap policy still applies, so a manual
// run that is still going is not joined by a second copy.
func (s *CronScheduler) fireReboot(ctx context.Context, t cronrepo.Task) {
	now := s.now()
	sched, err := cronpkg.Parse(t.Expr)
	if err != nil {
		// ListDueBoot only returns rows whose expression starts with @reboot;
		// this one is a definition the parser rejects.
		s.log.Warn("cron invalid expr", "task", t.ID, "expr", t.Expr, "err", err)
		s.record(ctx, t.ID, cronStatusInvalidExpr, "", time.Time{}, now)
		return
	}
	if !sched.Reboot {
		// "@reboot-something" parses as neither a macro nor five fields, so this
		// is unreachable through Parse; the guard keeps the type honest.
		s.log.Warn("cron boot row is not @reboot", "task", t.ID, "expr", t.Expr)
		return
	}
	unlock := lockCronRun(t.ID)
	defer unlock()
	if !s.notBusy(ctx, t, time.Time{}, now) {
		return
	}
	job, err := s.queue(ctx, t)
	if err != nil {
		s.log.Warn("cron reboot queue", "task", t.ID, "err", err)
		return
	}
	s.log.Info("cron.queued", "task", t.ID, "job", job.ID, "boot", "yes")
	s.record(ctx, t.ID, cronStatusQueued, job.ID, time.Time{}, now)
}

// nextFire parses the expression and computes the next window strictly after
// now. A definition that cannot be parsed is recorded as invalid_expr and left
// unscheduled; retrying it every tick would only rewrite last_run_at.
func (s *CronScheduler) nextFire(ctx context.Context, t cronrepo.Task, now time.Time) (time.Time, bool) {
	sched, err := cronpkg.Parse(t.Expr)
	if err != nil {
		s.log.Warn("cron invalid expr", "task", t.ID, "expr", t.Expr, "err", err)
		s.record(ctx, t.ID, cronStatusInvalidExpr, "", time.Time{}, now)
		return time.Time{}, false
	}
	if sched.Reboot {
		// A due @reboot row is a write bug: Due excludes next_run_at = 0, which
		// is the only schedule @reboot has. Unschedule it rather than firing it
		// on every tick.
		s.log.Warn("cron reboot task on the clock", "task", t.ID)
		s.record(ctx, t.ID, cronStatusNoNext, "", time.Time{}, now)
		return time.Time{}, false
	}
	next, ok := sched.Next(now)
	if !ok {
		s.log.Warn("cron expression has no next fire", "task", t.ID, "expr", t.Expr)
		s.record(ctx, t.ID, cronStatusNoNext, "", time.Time{}, now)
		return time.Time{}, false
	}
	return next, true
}

// notBusy applies the overlap policy. It reports false when this tick must not
// start a run, and records why for the skip case. A lookup failure is not
// recorded as a skip: the safe answer is to start nothing and leave the row due,
// because a second copy of a task whose previous run is still going is exactly
// what overlap=skip exists to prevent.
func (s *CronScheduler) notBusy(ctx context.Context, t cronrepo.Task, next, now time.Time) bool {
	if t.Overlap != cronrepo.OverlapSkip {
		return true
	}
	active, busy, err := s.jobs.ActiveForTarget(ctx, string(KindCronRun), t.ID)
	if err != nil {
		s.log.Warn("cron active lookup", "task", t.ID, "err", err)
		return false
	}
	if !busy {
		return true
	}
	s.log.Info("cron.skipped_overlap", "task", t.ID, "job", active.ID)
	s.record(ctx, t.ID, cronStatusSkippedOverlap, "", next, now)
	return false
}

// queue creates the node job for one task. It does not touch the task row: the
// caller records the schedule and the outcome once the row exists.
func (s *CronScheduler) queue(ctx context.Context, t cronrepo.Task) (jobrepo.Job, error) {
	raw, err := cronJobSpecOf(t)
	if err != nil {
		return jobrepo.Job{}, fmt.Errorf("spec: %w", err)
	}
	return s.jobs.Create(ctx, jobrepo.Job{
		ID:       "job_" + randomID(),
		Kind:     string(KindCronRun),
		Target:   t.ID,
		Priority: cronRunPriority,
		// The task's own budget; 0 in the column is the schema default, and the
		// runner's default applies only when a caller wrote a literal zero.
		RuntimeMax: t.TimeoutSec,
		SpecJSON:   string(raw),
	})
}

// record writes the tick's outcome and its next window in one statement, so a
// crash cannot leave last_run_at advanced with a stale next_run_at.
func (s *CronScheduler) record(ctx context.Context, id, status, jobID string, next, now time.Time) {
	if err := s.tasks.MarkRun(ctx, id, status, jobID, now, next); err != nil {
		s.log.Warn("cron mark run", "task", id, "status", status, "err", err)
	}
}
