package agentcore

// P4c-4 tests for the cron_run executor's mapping. The scope itself is exercised
// by job_cron_exec_test.go with a fake runner: no test here starts systemd, a
// child process or a network connection.

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"saopanel/internal/core/jobrepo"
)

// cronSpecJSON encodes the snapshot the scheduler stores in spec_json.
func cronSpecJSON(t *testing.T, spec cronJobSpec) string {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal cron spec: %v", err)
	}
	return string(raw)
}

func TestCronRunForShellSpec(t *testing.T) {
	raw := cronSpecJSON(t, cronJobSpec{
		TaskID: "nightly", Type: "shell", Command: `/bin/echo "two  words"`,
		RunAs: "root", TimeoutSec: 45,
	})
	run, err := cronRunFor(context.Background(),
		jobrepo.Job{ID: "job_1", Kind: string(KindCronRun), SpecJSON: raw}, nil)
	if err != nil {
		t.Fatalf("cron run: %v", err)
	}
	if run.ID != "job_1" || run.Kind != string(KindCronRun) || run.Target != "nightly" {
		t.Fatalf("run identity = %+v", run)
	}
	if run.RunAs != "root" || run.RuntimeMaxSec != 45 {
		t.Fatalf("run limits = run_as %q, timeout %d", run.RunAs, run.RuntimeMaxSec)
	}
	want := []string{"/bin/echo", "two  words"}
	if !reflect.DeepEqual(run.Command, want) {
		t.Fatalf("command = %v, want %v", run.Command, want)
	}
	if run.Cron != nil {
		t.Fatalf("a shell run carried a typed payload: %+v", run.Cron)
	}
}

func TestCronRunAcceptsSchedulerSpec(t *testing.T) {
	// The scheduler writes spec_json with cronJobSpecOf; the executor must
	// accept that exact shape without a second in-memory representation.
	raw, err := cronJobSpecOf(cronJobFixtureTask("nightly"))
	if err != nil {
		t.Fatalf("encode scheduler spec: %v", err)
	}
	run, err := cronRunFor(context.Background(),
		jobrepo.Job{ID: "job_sched", Kind: string(KindCronRun), SpecJSON: string(raw)}, nil)
	if err != nil {
		t.Fatalf("cron run: %v", err)
	}
	if run.Target != "nightly" || !reflect.DeepEqual(run.Command, []string{"/bin/echo", "hello"}) {
		t.Fatalf("scheduler spec mapped to %+v", run)
	}
}

func TestCronRunForTypedSpec(t *testing.T) {
	raw := cronSpecJSON(t, cronJobSpec{
		TaskID: "probe", Type: "url", TimeoutSec: 10,
		Params: json.RawMessage(`{"url":"https://example.com/health","method":"GET","expect_status":204}`),
	})
	run, err := cronRunFor(context.Background(),
		jobrepo.Job{ID: "job_2", Kind: string(KindCronRun), SpecJSON: raw}, nil)
	if err != nil {
		t.Fatalf("cron run: %v", err)
	}
	if len(run.Command) != 0 {
		t.Fatalf("a typed run carried an argv: %v", run.Command)
	}
	if run.Cron == nil {
		t.Fatal("typed run has no cron payload")
	}
	if run.Cron.Type != "url" || run.Cron.URL != "https://example.com/health" ||
		run.Cron.Method != "GET" || run.Cron.ExpectStatus != 204 {
		t.Fatalf("cron payload = %+v", *run.Cron)
	}
}

func TestCronRunForManualRowUsesTaskRow(t *testing.T) {
	fx := newCronJobFixture(t)
	task := fx.createTask(t, cronJobFixtureTask("manual"))
	// api_cron_write.go queues a manual run without spec_json; the executor
	// rebuilds the same snapshot from the row the job targets.
	run, err := cronRunFor(context.Background(),
		jobrepo.Job{ID: "job_manual", Kind: string(KindCronRun), Target: task.ID}, fx.tasks)
	if err != nil {
		t.Fatalf("cron run: %v", err)
	}
	if run.Target != task.ID || len(run.Command) != 2 || run.Command[0] != "/bin/echo" {
		t.Fatalf("manual run = %+v", run)
	}
	if run.RunAs != cronJobFixtureRunAs || run.RuntimeMaxSec != 30 {
		t.Fatalf("manual run limits = run_as %q, timeout %d", run.RunAs, run.RuntimeMaxSec)
	}
}

func TestCronRunDoesNotRepairCorruptSpec(t *testing.T) {
	fx := newCronJobFixture(t)
	task := fx.createTask(t, cronJobFixtureTask("nightly"))
	// The target exists, but this spec is not the empty manual shape: running
	// the task row instead would hide a corrupt snapshot.
	_, err := cronRunFor(context.Background(), jobrepo.Job{
		ID: "job_corrupt", Target: task.ID, SpecJSON: `{"command":"/bin/true"}`,
	}, fx.tasks)
	if err == nil {
		t.Fatal("a spec without task_id/type was repaired from the target")
	}
}

func TestCronRunRejectsBadSpec(t *testing.T) {
	cases := []struct{ name, raw string }{
		{"empty", ""},
		{"invalid json", "{"},
		{"missing task id", `{"type":"shell","command":"/bin/true"}`},
		{"missing type", `{"task_id":"x","command":"/bin/true"}`},
		{"unknown type", `{"task_id":"x","type":"wat"}`},
		{"empty command", `{"task_id":"x","type":"shell","command":"  "}`},
		{"unterminated quote", `{"task_id":"x","type":"shell","command":"echo \"open"}`},
		{"typed params", `{"task_id":"x","type":"url","params":7}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cronRunFor(context.Background(),
				jobrepo.Job{ID: "job_bad", Kind: string(KindCronRun), SpecJSON: tc.raw}, nil)
			if err == nil {
				t.Fatalf("spec %q was accepted", tc.raw)
			}
		})
	}
}

func TestSplitCronCommand(t *testing.T) {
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
		got, err := splitCronCommand(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q = %v, want %v", in, got, want)
		}
	}
	for _, bad := range []string{`/bin/echo "open`, `/bin/echo trailing\`} {
		if _, err := splitCronCommand(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}
