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
	"time"

	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
)

// TickEvery is how often the scheduler looks at the clock. A task can fire up to
// this late; a smaller value costs a query per tick and buys punctuality nobody
// can see on a one-minute task.
const TickEvery = 5 * time.Second

// Submitter is the part of the job service the scheduler uses.
type Submitter interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
}

// Tasks is the part of the cron store the scheduler uses.
type Tasks interface {
	Due(ctx context.Context, now time.Time) ([]cronstore.Task, error)
	MarkRun(ctx context.Context, id, status, jobID string, now time.Time) error
}

// Scheduler turns due tasks into cron_run jobs.
type Scheduler struct {
	tasks Tasks
	jobs  Submitter
	log   *slog.Logger
	now   func() time.Time
}

// New builds a scheduler.
func New(tasks Tasks, j Submitter, lg *slog.Logger, now func() time.Time) *Scheduler {
	if lg == nil {
		lg = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Scheduler{tasks: tasks, jobs: j, log: lg, now: now}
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
	argv, err := SplitCommand(t.Command)
	if err != nil {
		s.record(ctx, t, cronstore.StatusSkippedOverlap, "", err)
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
		Command:  argv,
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
