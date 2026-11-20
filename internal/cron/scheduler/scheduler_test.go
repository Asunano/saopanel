package scheduler

// The scheduler's contract: due tasks become jobs, an unfinished run is skipped
// rather than doubled, and a tick that cannot run records why.

import (
	"context"
	"testing"
	"time"

	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
)

type fakeTasks struct {
	boots  []string
	all    []cronstore.Task
	due    []cronstore.Task
	marked []string
	status []string
	jobID  []string
}

func (f *fakeTasks) Due(context.Context, time.Time) ([]cronstore.Task, error) {
	return f.due, nil
}

func (f *fakeTasks) All(context.Context) ([]cronstore.Task, error) {
	return f.all, nil
}

func (f *fakeTasks) MarkBoot(_ context.Context, id, bootID string, _ time.Time) error {
	f.boots = append(f.boots, id+"@"+bootID)
	return nil
}

func (f *fakeTasks) MarkRun(_ context.Context, id, status, jobID string, _ time.Time) error {
	f.marked = append(f.marked, id)
	f.status = append(f.status, status)
	f.jobID = append(f.jobID, jobID)
	return nil
}

type fakeJobs struct {
	existing []jobs.Job
	submits  []jobs.Spec
}

func (f *fakeJobs) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	f.submits = append(f.submits, spec)
	return jobs.Job{ID: "j" + string(rune('0'+len(f.submits))), Kind: spec.Kind, Target: spec.Target}, true, nil
}

func (f *fakeJobs) List(context.Context, int) ([]jobs.Job, error) { return f.existing, nil }

func now() time.Time { return time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC) }

// TestTickSubmitsADueTask: one due task, one job, one record.
func TestTickSubmitsADueTask(t *testing.T) {
	tasks := &fakeTasks{due: []cronstore.Task{{ID: "hello", Command: "/bin/echo hello", Expr: "* * * * *"}}}
	q := &fakeJobs{}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d, want 1", len(q.submits))
	}
	spec := q.submits[0]
	if spec.Kind != jobs.KindCronRun || spec.Target != "hello" {
		t.Fatalf("spec = %+v", spec)
	}
	if len(spec.Command) != 2 || spec.Command[0] != "/bin/echo" || spec.Command[1] != "hello" {
		t.Fatalf("command = %v, want [/bin/echo hello]", spec.Command)
	}
	if len(tasks.status) != 1 || tasks.status[0] != cronstore.StatusSubmitted {
		t.Fatalf("status = %v", tasks.status)
	}
}

// TestOverlapIsSkippedAndRecorded: a task whose previous run is still going is
// skipped_overlap, not started twice.
func TestOverlapIsSkippedAndRecorded(t *testing.T) {
	tasks := &fakeTasks{due: []cronstore.Task{
		{ID: "slow", Command: "/bin/sleep 90", Expr: "* * * * *", Overlap: cronstore.OverlapSkip}}}
	q := &fakeJobs{existing: []jobs.Job{
		{ID: "j1", Kind: jobs.KindCronRun, Target: "slow", Status: jobs.StatusRunning}}}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("a second copy was submitted: %+v", q.submits)
	}
	if tasks.status[0] != cronstore.StatusSkippedOverlap {
		t.Fatalf("status = %q, want skipped_overlap", tasks.status[0])
	}
}

// TestOverlapAllowStartsAnyway: the escape hatch, for tasks that are idempotent.
func TestOverlapAllowStartsAnyway(t *testing.T) {
	tasks := &fakeTasks{due: []cronstore.Task{
		{ID: "slow", Command: "/bin/sleep 90", Expr: "* * * * *", Overlap: cronstore.OverlapAllow}}}
	q := &fakeJobs{existing: []jobs.Job{
		{ID: "j1", Kind: jobs.KindCronRun, Target: "slow", Status: jobs.StatusRunning}}}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d, want 1", len(q.submits))
	}
}

// TestAnUnrunnableCommandIsRecorded: an unterminated quote must not become a
// job that fails for a reason nobody can see.
func TestAnUnrunnableCommandIsRecorded(t *testing.T) {
	tasks := &fakeTasks{due: []cronstore.Task{
		{ID: "broken", Command: `/bin/echo "unterminated`, Expr: "* * * * *"}}}
	q := &fakeJobs{}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("a broken command became a job: %+v", q.submits)
	}
	if len(tasks.marked) != 1 {
		t.Fatalf("the tick was not recorded")
	}
}

// TestSplitCommand: the splitter is what stands between a task and a shell.
func TestSplitCommand(t *testing.T) {
	cases := map[string][]string{
		`/bin/echo hello`:             {"/bin/echo", "hello"},
		`/bin/echo "two  words"`:      {"/bin/echo", "two  words"},
		`/bin/echo 'a b'`:             {"/bin/echo", "a b"},
		`/bin/echo ""`:                {"/bin/echo", ""},
		`/usr/bin/env FOO=1 /bin/yes`: {"/usr/bin/env", "FOO=1", "/bin/yes"},
		`/bin/echo a\ b`:              {"/bin/echo", "a b"},
		`  /bin/echo   spaced  `:      {"/bin/echo", "spaced"},
	}
	for in, want := range cases {
		got, err := SplitCommand(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%q = %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%q = %v, want %v", in, got, want)
			}
		}
	}
	if _, err := SplitCommand(`/bin/echo "open`); err == nil {
		t.Fatal("an unterminated double quote was accepted")
	}
	if _, err := SplitCommand(`/bin/echo trailing\`); err == nil {
		t.Fatal("a trailing backslash was accepted")
	}
}

// TestRebootTasksRunOnceWhenTheSchedulerStarts: @reboot has no clock, so the only
// moment it can fire is this one.
func TestRebootTasksRunOnceWhenTheSchedulerStarts(t *testing.T) {
	tasks := &fakeTasks{all: []cronstore.Task{
		{ID: "boot", Command: "/bin/echo booted", Expr: "@reboot", Enabled: true, Backend: cronstore.BackendInternal},
		{ID: "later", Command: "/bin/echo later", Expr: "0 3 * * *", Enabled: true, Backend: cronstore.BackendInternal},
	}}
	q := &fakeJobs{}
	s := New(tasks, q, nil, now)
	s.RunReboot(context.Background())
	if len(q.submits) != 1 || q.submits[0].Target != "boot" {
		t.Fatalf("submits = %+v, want only boot", q.submits)
	}
}

// TestAMissedWindowIsRecordedNotReplayed: the default is to skip a window that is
// long gone, and to say so.
func TestAMissedWindowIsRecordedNotReplayed(t *testing.T) {
	due := now().Add(-10 * time.Minute)
	tasks := &fakeTasks{due: []cronstore.Task{
		{ID: "old", Command: "/bin/echo late", Expr: "* * * * *", Enabled: true, NextRunAt: due.UnixMilli()}}}
	q := &fakeJobs{}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("a missed window was replayed: %+v", q.submits)
	}
	if tasks.status[0] != cronstore.StatusMissed {
		t.Fatalf("status = %q, want missed", tasks.status[0])
	}
	// With catch_up the same task runs.
	tasks.status = nil
	tasks.due[0].CatchUp = true
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("catch_up did not run it: %+v", q.submits)
	}
}

// TestRebootRunsOncePerBoot: @reboot is "once per boot", not "once per panel
// start" - an upgrade, a crash and a manual restart would otherwise run it three
// times on the same afternoon.
func TestRebootRunsOncePerBoot(t *testing.T) {
	tasks := &fakeTasks{all: []cronstore.Task{
		{ID: "boot", Command: "/bin/echo booted", Expr: "@reboot", Enabled: true,
			Backend: cronstore.BackendInternal},
	}}
	q := &fakeJobs{}
	boot := "boot-A\n"
	s := New(tasks, q, nil, now)
	s.readBoot = func() (string, error) { return boot, nil }

	s.RunReboot(context.Background())
	if len(q.submits) != 1 {
		t.Fatalf("first boot: submits = %d, want 1", len(q.submits))
	}
	if len(tasks.boots) != 1 || tasks.boots[0] != "boot@boot-A" {
		t.Fatalf("boots = %v", tasks.boots)
	}

	// The panel restarts on the same boot: the task has recorded this boot id, so
	// nothing runs again.
	tasks.all[0].LastBootID = "boot-A"
	s2 := New(tasks, q, nil, now)
	s2.readBoot = func() (string, error) { return boot, nil }
	s2.RunReboot(context.Background())
	if len(q.submits) != 1 {
		t.Fatalf("a panel restart re-ran @reboot: %d submits", len(q.submits))
	}

	// A real reboot is a different id, and it runs again.
	s3 := New(tasks, q, nil, now)
	s3.readBoot = func() (string, error) { return "boot-B\n", nil }
	s3.RunReboot(context.Background())
	if len(q.submits) != 2 {
		t.Fatalf("a new boot did not run @reboot: %d submits", len(q.submits))
	}
}

// TestRunAsReachesTheJob: the scheduler is the only path from a task row to a
// job for scheduled runs; a row that says root must arrive at the queue as root
// (M2 tail: the default is saopanel, and the exception travels with the task).
func TestRunAsReachesTheJob(t *testing.T) {
	tasks := &fakeTasks{due: []cronstore.Task{{
		ID: "root-task", Name: "root task", Command: "/bin/true", Expr: "* * * * *",
		RunAs: cronstore.RunAsRoot, Enabled: true, NextRunAt: now().UnixMilli(),
	}}}
	q := &fakeJobs{}
	s := New(tasks, q, nil, now)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d", len(q.submits))
	}
	if q.submits[0].RunAs != jobs.RunAsRoot {
		t.Fatalf("run_as = %q, want root", q.submits[0].RunAs)
	}
}

// readyQueue is a queue that can say whether an agent is connected.
type readyQueue struct {
	*fakeJobs
	ready bool
}

func (r *readyQueue) ExecutorReady() bool { return r.ready }

// TestRebootWaitsForAnExecutor: a panel restart returns before the agent has
// reconnected. Submitting into that gap used to mark the boot as done while the
// job answered executor_unavailable - the task then never ran that boot.
func TestRebootWaitsForAnExecutor(t *testing.T) {
	tasks := &fakeTasks{all: []cronstore.Task{{
		ID: "boot", Command: "/bin/echo booted", Expr: "@reboot", Enabled: true,
		Backend: cronstore.BackendInternal,
	}}}
	q := &readyQueue{fakeJobs: &fakeJobs{}, ready: false}
	s := New(tasks, q, nil, now)

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	s.RunReboot(ctx)
	if len(q.submits) != 0 {
		t.Fatalf("submitted with no executor: %+v", q.submits)
	}
	if len(tasks.boots) != 0 {
		t.Fatalf("recorded a boot that never ran: %v", tasks.boots)
	}

	// The agent is back; the next start (same boot) runs it once.
	q.ready = true
	s.RunReboot(context.Background())
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d, want 1", len(q.submits))
	}
	if len(tasks.boots) != 1 {
		t.Fatalf("boots = %v, want one", tasks.boots)
	}
}
