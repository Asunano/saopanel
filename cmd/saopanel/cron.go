package main

// `saopanel cron run --id <task>`: the entry a system crontab calls.
//
// Why a wrapper instead of the task's own command in the crontab:
//
//   - the crontab line then carries an id, not a command. A task whose command is
//     edited in the panel takes effect without rewriting anybody's crontab, and a
//     crontab line cannot be used to run something the panel never saw;
//   - the run goes through the same job queue as everything else, so it gets the
//     timeout, the log table, the history and the overlap rule;
//   - the panel's own view of "what ran" stays true even for a run crond started
//     while the panel was down: the job waits in the queue until the panel is back.
//
// It talks to the database directly, not to the HTTP API: crond has no session, and
// inventing a token for it would be a second authentication story on top of the one
// the panel already has.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/cron/scheduler"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
	"saopanel/internal/store/writer"
)

// cronRunExitBusy is what a crontab caller sees when the task is already running.
// It is not zero: crond does not collect exit codes, but a human running the same
// line to debug it does.
const cronRunExitBusy = 1

func runCronCmd(args []string) error {
	fs := flag.NewFlagSet("saopanel cron", flag.ContinueOnError)
	var dataDir, id string
	fs.StringVar(&dataDir, "data", "", "panel data directory (defaults to the configured one)")
	fs.StringVar(&id, "id", "", "task id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if id == "" {
		return errors.New("usage: saopanel cron run --id <task>")
	}
	if dataDir == "" {
		dataDir = defaultDataDir
	}
	return cronRun(context.Background(), dataDir, id)
}

func cronRun(ctx context.Context, dataDir, id string) error {
	db, err := store.Open(ctx, filepath.Join(dataDir, "saopanel.db"))
	if err != nil {
		return fmt.Errorf("open the panel database: %w", err)
	}
	defer db.Close()

	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 10 * time.Millisecond})
	if err != nil {
		return err
	}
	w.Start(ctx)
	defer w.Close()

	tasks := cronstore.New(db.SQL(), w, nil)
	t, err := tasks.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("no such task: %w", err)
	}
	if !t.Enabled {
		return fmt.Errorf("task %s is disabled", id)
	}
	argv, err := scheduler.SplitCommand(t.Command)
	if err != nil {
		return err
	}
	svc, err := jobs.New(jobs.Options{
		DB: db.SQL(), Writer: w, Logger: nil, DataDir: dataDir,
		DBPath: filepath.Join(dataDir, "saopanel.db"),
	})
	if err != nil {
		return err
	}
	if running(ctx, svc, id) {
		// Overlap skip is the default and it applies here too: crond fires on the
		// minute whether or not the last run finished.
		if t.Overlap == cronstore.OverlapSkip {
			fmt.Fprintf(os.Stderr, "saopanel: task %s is still running, skipped\n", id)
			return fmt.Errorf("skipped_overlap")
		}
	}
	job, _, err := svc.Submit(ctx, jobs.Spec{
		Kind: jobs.KindCronRun, Target: t.ID, Priority: jobs.PrioritySchedule,
		Command: argv, RuntimeMaxSec: t.TimeoutSec,
	})
	if err != nil {
		return err
	}
	if err := tasks.MarkRun(ctx, t.ID, cronstore.StatusSubmitted, job.ID, time.Now()); err != nil {
		return err
	}
	fmt.Printf("job %s queued for task %s\n", job.ID, id)
	return nil
}

func running(ctx context.Context, svc *jobs.Service, taskID string) bool {
	list, err := svc.List(ctx, 100)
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
