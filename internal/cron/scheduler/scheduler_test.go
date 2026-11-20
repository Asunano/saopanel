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
	due    []cronstore.Task
	marked []string
	status []string
	jobID  []string
}

func (f *fakeTasks) Due(context.Context, time.Time) ([]cronstore.Task, error) {
	return f.due, nil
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
