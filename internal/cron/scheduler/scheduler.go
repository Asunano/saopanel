// Package scheduler runs the internal cron backend: a ticker that turns due
// tasks into jobs.
//
// It is deliberately small. The queue already knows how to run one thing at a
// time, keep a log, and survive a restart; the scheduler's whole job is to look
// at the clock, decide which tasks are due, and refuse to start a second copy of
// one that is still running.
package scheduler

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	cronpkg "saopanel/internal/cron"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
)

// TickEvery is how often the scheduler looks at the clock. A task can fire up to
// this late; a smaller value costs a query per tick and buys punctuality nobody
// can see on a one-minute task.
const TickEvery = 30 * time.Second

// MissedAfter is how late a run may start and still count as the window it was
// meant for. Anything later is a missed window: recorded, not replayed.
const MissedAfter = time.Minute

// Submitter is the part of the job service the scheduler uses.
type Submitter interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
}

// Tasks is the part of the cron store the scheduler uses.
type Tasks interface {
	Due(ctx context.Context, now time.Time) ([]cronstore.Task, error)
	All(ctx context.Context) ([]cronstore.Task, error)
	MarkBoot(ctx context.Context, id, bootID string, now time.Time) error
	MarkRun(ctx context.Context, id, status, jobID string, now time.Time) error
}

// Scheduler turns due tasks into cron_run jobs.
type Scheduler struct {
	tasks Tasks
	jobs  Submitter
	log   *slog.Logger
	now   func() time.Time
	// readBoot reads /proc/sys/kernel/random/boot_id. A field so a test can
	// describe two boots without rebooting anything.
	readBoot func() (string, error)
}

// New builds a scheduler.
func New(tasks Tasks, j Submitter, lg *slog.Logger, now func() time.Time) *Scheduler {
	if lg == nil {
		lg = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Scheduler{tasks: tasks, jobs: j, log: lg, now: now, readBoot: readBootID}
}

// readBootID is the real one.
func readBootID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Run ticks until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(TickEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Tick(ctx); err != nil {
				s.log.Warn("cron tick", "err", err)
			}
		}
	}
}

// RunReboot runs the @reboot tasks once per boot.
//
// "Once per boot", not "once per panel start": the panel is restarted by every
// upgrade, by a crash and by hand, and a task that was meant to run when the box
// came up would otherwise run four times on a bad afternoon. The boot id from
// /proc is what distinguishes the two, and it is compared against what each task
// recorded last time.
func (s *Scheduler) RunReboot(ctx context.Context) {
	// A panel restart returns before the agent has reconnected. Waiting here is
	// what makes "once per boot" also mean "it actually ran this boot": without
	// it the submit answers executor_unavailable, the boot id is still recorded,
	// and the task never gets its one chance.
	if !s.waitExecutor(ctx) {
		s.log.Warn("cron.reboot", "skipped", "no executor became ready; will retry on the next panel start")
		return
	}
	boot := s.bootID()
	all, err := s.tasks.All(ctx)
	if err != nil {
		s.log.Warn("cron reboot", "err", err)
		return
	}
	for _, t := range all {
		if !t.Enabled || t.Backend != cronstore.BackendInternal ||
			!strings.HasPrefix(strings.TrimSpace(t.Expr), "@reboot") {
			continue
		}
		if boot != "" && t.LastBootID == boot {
			s.log.Info("cron.reboot", "task", t.ID, "skipped", "already ran in this boot")
			continue
		}
		s.run(ctx, t)
		if boot != "" {
			if err := s.tasks.MarkBoot(ctx, t.ID, boot, s.now()); err != nil {
				s.log.Warn("cron reboot mark", "task", t.ID, "err", err)
			}
		}
	}
}

// rebootWait bounds how long a start waits for an agent. Two minutes covers a
// slow reconnect without turning a broken deployment into a silent queue.
const rebootWait = 2 * time.Minute

// waitExecutor polls the queue until it can take a job. A queue without the
// method (a test fake) is treated as ready.
func (s *Scheduler) waitExecutor(ctx context.Context) bool {
	r, ok := s.jobs.(interface{ ExecutorReady() bool })
	if !ok || r.ExecutorReady() {
		return true
	}
	deadline := time.NewTimer(rebootWait)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
			if r.ExecutorReady() {
				return true
			}
		}
	}
}

// bootID reads the kernel's boot identifier. An empty answer means the platform
// has none, and then @reboot degrades to "once per panel start", which is the old
// behaviour rather than no behaviour.
func (s *Scheduler) bootID() string {
	if s.readBoot == nil {
		return ""
	}
	raw, err := s.readBoot()
	if err != nil {
		s.log.Warn("cron boot id", "err", err)
		return ""
	}
	return strings.TrimSpace(raw)
}

// Tick runs everything that is due right now. It is exported so a test can drive
// the clock instead of waiting for it.
func (s *Scheduler) Tick(ctx context.Context) error {
	due, err := s.tasks.Due(ctx, s.now())
	if err != nil {
		return err
	}
	for _, t := range due {
		s.run(ctx, t)
	}
	return nil
}

// run submits one task, or records why it did not.
func (s *Scheduler) run(ctx context.Context, t cronstore.Task) {
	if !t.CatchUp && t.NextRunAt > 0 &&
		s.now().Sub(time.UnixMilli(t.NextRunAt)) > MissedAfter {
		// The window is gone. Skipping is the default because a catch-up storm after
		// an outage is worse than a hole in the history.
		s.log.Info("cron.missed", "task", t.ID, "due_at", t.NextRunAt)
		s.record(ctx, t, cronstore.StatusMissed, "", nil)
		return
	}
	if t.Overlap == cronstore.OverlapSkip && s.running(ctx, t.ID) {
		// The previous run has not finished. Record the tick rather than starting
		// a second copy: two "sleep 90" tasks a minute apart is how a box fills up.
		s.log.Info("cron.skipped_overlap", "task", t.ID)
		s.record(ctx, t, cronstore.StatusSkippedOverlap, "", nil)
		return
	}
	spec := jobs.Spec{
		Kind:     jobs.KindCronRun,
		Target:   t.ID,
		Priority: jobs.PrioritySchedule,
		RunAs:    t.RunAs,
		// The task's own budget used to be applied only by "run now"; a
		// scheduled run fell back to the scope's two hours.
		RuntimeMaxSec: t.TimeoutSec,
	}
	if t.IsShell() {
		argv, err := SplitCommand(t.Command)
		if err != nil {
			s.record(ctx, t, cronstore.StatusSkippedOverlap, "", err)
			return
		}
		spec.Command = argv
	} else {
		spec.Cron = t.CronPayload(cronpkg.LogRoots(paths.Default().Log()))
	}
	job, _, err := s.jobs.Submit(ctx, spec)
	if err != nil {
		s.log.Warn("cron submit", "task", t.ID, "err", err)
		return
	}
	s.log.Info("cron.submitted", "task", t.ID, "job", job.ID)
	s.record(ctx, t, cronstore.StatusSubmitted, job.ID, nil)
}

// running reports whether a cron_run job for this task is still going.
func (s *Scheduler) running(ctx context.Context, taskID string) bool {
	list, err := s.jobs.List(ctx, 100)
	if err != nil {
		return false
	}
	for _, j := range list {
		if j.Kind == jobs.KindCronRun && j.Target == taskID && !j.Status.Terminal() {
			return true
		}
	}
	return false
}

func (s *Scheduler) record(ctx context.Context, t cronstore.Task, status, jobID string, err error) {
	if err != nil {
		s.log.Warn("cron task is not runnable", "task", t.ID, "err", err)
	}
	if e := s.tasks.MarkRun(ctx, t.ID, status, jobID, s.now()); e != nil {
		s.log.Warn("cron mark run", "task", t.ID, "err", e)
	}
}
