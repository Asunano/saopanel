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
