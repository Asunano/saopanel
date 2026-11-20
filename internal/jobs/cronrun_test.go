package jobs

// A cron task is an argv, not a shell line. This is the test that keeps it that
// way: the command runs, its output lands in the job's log writer, and a shell
// metacharacter is just a character in an argument.

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunCommandRunsArgvWithoutAShell(t *testing.T) {
	var out bytes.Buffer
	var lastPct int
	if err := runCommand(context.Background(), []string{"/bin/echo", "a;b", "$HOME", "*"},
		func(p int, _ string) { lastPct = p }, &out); err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	got := strings.TrimSpace(out.String())
	if got != "a;b $HOME *" {
		t.Fatalf("output = %q: something expanded it, which means a shell", got)
	}
	if lastPct != 100 {
		t.Fatalf("progress = %d, want 100", lastPct)
	}
}

func TestRunCommandReportsAFailure(t *testing.T) {
	var out bytes.Buffer
	err := runCommand(context.Background(), []string{"/bin/false"}, func(int, string) {}, &out)
	if err == nil {
		t.Fatal("/bin/false was reported as success")
	}
	if !strings.Contains(err.Error(), "cron_run") {
		t.Fatalf("error = %v", err)
	}
}

// TestCronRunKeepsItsCommandOnTheRow: the argv has to survive the row, because
// the child reads the row and a retry runs from it. It was carried only in the
// in-memory Spec for one release, and every scheduled job died with "empty
// command" the moment it reached a process that had not submitted it.
func TestCronRunKeepsItsCommandOnTheRow(t *testing.T) {
	svc, cancel := newTestService(t, script(t, "sleep 0.1"))
	defer cancel()
	j, created, err := svc.Submit(context.Background(), Spec{
		Kind: KindCronRun, Target: "task", Priority: PriorityManual,
		Command: []string{"/bin/echo", "a b", "$HOME"}})
	if err != nil || !created {
		t.Fatalf("submit: %v created=%v", err, created)
	}
	got, err := svc.Get(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Command) != 3 || got.Command[1] != "a b" {
		t.Fatalf("command = %v, want the argv as submitted", got.Command)
	}
	waitStatus(t, svc, j.ID, StatusSucceeded)
}

// TestChildLogCarriesTheCommandsOutput: execute() has to write through the tail,
// not straight into the rotating file, or a task's output never reaches
// job_logs - which is where the panel reads it from.
func TestChildLogCarriesTheCommandsOutput(t *testing.T) {
	var file bytes.Buffer
	var sink fakeSink
	tail := &logTail{file: &file, batch: NewLogBatcher(&sink, nil), jobID: "j1"}
	if err := runCommand(context.Background(), []string{"/bin/echo", "hello log"},
		func(int, string) {}, tail); err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	tail.flush()
	// In the child this is batch.Forget's job; the test flushes by hand.
	tail.batch.Flush("j1")
	if !strings.Contains(file.String(), "hello log") {
		t.Fatal("the file did not get the output")
	}
	if !sink.has("hello log") {
		t.Fatalf("job_logs did not get the output: %+v", sink.lines)
	}
}

type fakeSink struct {
	lines []LogLine
	last  int64
}

func (f *fakeSink) AppendLogs(_ context.Context, _ string, lines []LogLine) error {
	f.lines = append(f.lines, lines...)
	for _, l := range lines {
		if l.Seq > f.last {
			f.last = l.Seq
		}
	}
	return nil
}

func (f *fakeSink) LastLogSeq(context.Context, string) (int64, error) { return f.last, nil }

func (f *fakeSink) has(s string) bool {
	for _, l := range f.lines {
		if strings.Contains(l.Line, s) {
			return true
		}
	}
	return false
}
