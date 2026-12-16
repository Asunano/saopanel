package agentcore

// P4c-4 tests for the cron_run executor. Every test runs against a real node
// database created by store.OpenNode; the scope is either never reached (a bad
// spec) or replaced by a fake runner, so nothing here needs systemd, a real
// child process or a network.

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

const cronJobFixtureRunAs = "saopanel"

// cronJobFixtureTask is one schedulable shell task. The caller varies only the
// id; the fields are what the mapping and write-back assertions read.
func cronJobFixtureTask(id string) cronrepo.Task {
	return cronrepo.Task{
		ID: id, Name: "Nightly", Expr: "0 3 * * *", Command: "/bin/echo hello",
		Type: cronrepo.TypeShell, RunAs: cronJobFixtureRunAs, TimeoutSec: 30,
		Enabled: true,
	}
}

type cronJobFixture struct {
	tasks *cronrepo.Repo
	jobs  *jobrepo.Repo
	db    *store.DB
	logs  *syncBuffer
}

func newCronJobFixture(t *testing.T) *cronJobFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	return &cronJobFixture{
		tasks: cronrepo.New(db.SQL(), "n_cron", time.Now),
		jobs:  jobrepo.New(db.SQL(), "n_cron", time.Now),
		db:    db,
		logs:  &syncBuffer{},
	}
}

func (fx *cronJobFixture) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(fx.logs, nil))
}

func (fx *cronJobFixture) runner() *JobRunner {
	return NewJobRunner(fx.jobs, fx.logger(), JobRunnerOptions{
		PollInterval: 5 * time.Millisecond, DefaultRuntimeMax: 2 * time.Second,
	})
}

func (fx *cronJobFixture) createTask(t *testing.T, task cronrepo.Task) cronrepo.Task {
	t.Helper()
	row, err := fx.tasks.Create(context.Background(), task)
	if err != nil {
		t.Fatalf("create task %s: %v", task.ID, err)
	}
	return row
}

func (fx *cronJobFixture) createJob(t *testing.T, job jobrepo.Job) jobrepo.Job {
	t.Helper()
	if job.Kind == "" {
		job.Kind = string(KindCronRun)
	}
	if job.Target == "" {
		job.Target = "nightly"
	}
	row, err := fx.jobs.Create(context.Background(), job)
	if err != nil {
		t.Fatalf("create job %s: %v", job.ID, err)
	}
	return row
}

func (fx *cronJobFixture) job(t *testing.T, id string) jobrepo.Job {
	t.Helper()
	row, err := fx.jobs.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get job %s: %v", id, err)
	}
	return row
}

func (fx *cronJobFixture) task(t *testing.T, id string) cronrepo.Task {
	t.Helper()
	row, err := fx.tasks.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get task %s: %v", id, err)
	}
	return row
}

func (fx *cronJobFixture) logText(t *testing.T, id string) string {
	t.Helper()
	lines, err := fx.jobs.Logs(context.Background(), id, 0, 1000)
	if err != nil {
		t.Fatalf("logs of %s: %v", id, err)
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.Line)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRegisterCronExecutorsWiresKind(t *testing.T) {
	fx := newCronJobFixture(t)
	runner := fx.runner()
	// A missing agent and store are wiring bugs to report, not reasons to leave
	// the kind unwired: the job then fails with this executor's message.
	RegisterCronExecutors(nil, runner, nil, nil)
	if _, ok := runner.executor(string(KindCronRun)); !ok {
		t.Fatal("cron_run was not registered")
	}
	RegisterCronExecutors(nil, nil, nil, nil) // nil runner must not panic
}

func TestCronExecutorBadSpecFailsJob(t *testing.T) {
	fx := newCronJobFixture(t)
	runner := fx.runner()
	RegisterCronExecutors(&Agent{log: fx.logger()}, runner, fx.tasks, fx.db)
	job := fx.createJob(t, jobrepo.Job{ID: "job_bad", Target: "ghost", SpecJSON: "{"})

	handled, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if !handled {
		t.Fatal("the queued job was not handled")
	}
	got := fx.job(t, job.ID)
	wantJobStatus(t, got, jobrepo.StatusFailed)
	if !strings.Contains(got.Message, "spec") {
		t.Fatalf("failure message %q does not name the spec", got.Message)
	}
}

func TestCronExecutorSuccessWritesBack(t *testing.T) {
	fx := newCronJobFixture(t)
	task := fx.createTask(t, cronJobFixtureTask("nightly"))
	runner := fx.runner()
	runner.Register(string(KindCronRun), cronExecutorWith(nil, fx.tasks,
		func(_ context.Context, out chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
			out <- protocol.Frame{Type: protocol.TypeJobLog,
				JobLog: &protocol.JobLog{ID: run.ID, Line: "hello from cron"}}
			out <- protocol.Frame{Type: protocol.TypeJobProgress,
				JobProgress: &protocol.JobProgress{ID: run.ID, Percent: 100, Message: "done"}}
			return protocol.JobResult{ID: run.ID, OK: true, ExitCode: jobIntPtr(0), Msg: "done"}
		}))
	spec := cronSpecJSON(t, cronJobSpec{TaskID: task.ID, Type: "shell",
		Command: "/bin/true", RunAs: cronJobFixtureRunAs, TimeoutSec: 30})
	job := fx.createJob(t, jobrepo.Job{ID: "job_ok", Target: task.ID, SpecJSON: spec})

	handled, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if !handled {
		t.Fatal("the queued job was not handled")
	}
	got := fx.job(t, job.ID)
	wantJobStatus(t, got, jobrepo.StatusSucceeded)
	if got.Message != "done" {
		t.Fatalf("message = %q, want the scope's message", got.Message)
	}
	if got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("exit code = %v, want 0", got.ExitCode)
	}
	wantJobLog(t, fx.logText(t, job.ID), "hello from cron")
	row := fx.task(t, task.ID)
	if row.LastStatus != cronStatusSucceeded || row.LastJobID != job.ID || row.LastRunAt.IsZero() {
		t.Fatalf("task write-back = status %q job %q at %v",
			row.LastStatus, row.LastJobID, row.LastRunAt)
	}
}

func TestCronExecutorFailureWritesBack(t *testing.T) {
	fx := newCronJobFixture(t)
	task := fx.createTask(t, cronJobFixtureTask("nightly"))
	runner := fx.runner()
	runner.Register(string(KindCronRun), cronExecutorWith(nil, fx.tasks,
		func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
			return protocol.JobResult{ID: run.ID, Code: "job_failed", Msg: "boom",
				ExitCode: jobIntPtr(3)}
		}))
	spec := cronSpecJSON(t, cronJobSpec{TaskID: task.ID, Type: "shell",
		Command: "/bin/true", RunAs: cronJobFixtureRunAs, TimeoutSec: 30})
	job := fx.createJob(t, jobrepo.Job{ID: "job_fail", Target: task.ID, SpecJSON: spec})

	handled, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if !handled {
		t.Fatal("the queued job was not handled")
	}
	got := fx.job(t, job.ID)
	wantJobStatus(t, got, jobrepo.StatusFailed)
	if got.Message != "boom" {
		t.Fatalf("message = %q, want the scope's error", got.Message)
	}
	if got.ExitCode == nil || *got.ExitCode != 3 {
		t.Fatalf("exit code = %v, want 3", got.ExitCode)
	}
	row := fx.task(t, task.ID)
	if row.LastStatus != cronStatusFailed || row.LastJobID != job.ID {
		t.Fatalf("task write-back = status %q job %q", row.LastStatus, row.LastJobID)
	}
}

func TestCronExecutorEmptySpecUsesManualTarget(t *testing.T) {
	fx := newCronJobFixture(t)
	task := fx.createTask(t, cronJobFixtureTask("nightly"))
	runner := fx.runner()
	var gotRun protocol.JobRun
	runner.Register(string(KindCronRun), cronExecutorWith(nil, fx.tasks,
		func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
			gotRun = run
			return protocol.JobResult{ID: run.ID, OK: true, ExitCode: jobIntPtr(0)}
		}))
	// jobrepo stores "{}" for an empty spec, which is what a manual POST /run
	// leaves behind today. The target still names the definition.
	job := fx.createJob(t, jobrepo.Job{ID: "job_manual", Target: task.ID})

	if _, err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("run once: %v", err)
	}
	wantJobStatus(t, fx.job(t, job.ID), jobrepo.StatusSucceeded)
	if gotRun.Target != task.ID || gotRun.RunAs != cronJobFixtureRunAs ||
		gotRun.RuntimeMaxSec != 30 || len(gotRun.Command) != 2 {
		t.Fatalf("manual run = %+v", gotRun)
	}
}
