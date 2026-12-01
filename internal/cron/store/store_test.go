package cronstore

import (
	"path/filepath"
	"testing"

	"saopanel/internal/cron"
)

// TestRunAsDefaultsToTheServiceUser: the default is the whole point of 0012.
// A task that names nobody must not inherit the agent's root identity.
func TestRunAsDefaultsToTheServiceUser(t *testing.T) {
	task, err := Normalize(Task{ID: "hello", Expr: "* * * * *", Command: "/bin/echo hi"})
	if err != nil {
		t.Fatal(err)
	}
	if task.RunAs != RunAsService {
		t.Fatalf("run_as = %q, want %q", task.RunAs, RunAsService)
	}
}

// TestRootTaskNeedsAName: the operator confirms a root task by typing its name,
// so a nameless root task is not storable.
func TestRootTaskNeedsAName(t *testing.T) {
	_, err := Normalize(Task{ID: "hello", Expr: "* * * * *", Command: "/bin/echo hi", RunAs: RunAsRoot})
	if err == nil {
		t.Fatal("a root task without a name was accepted")
	}
	if _, err := Normalize(Task{ID: "hello", Name: "hello root", Expr: "* * * * *",
		Command: "/bin/echo hi", RunAs: RunAsRoot}); err != nil {
		t.Fatalf("a named root task was rejected: %v", err)
	}
}

// TestRunAsIsAClosedSet: "toor" is not a user, and silently falling back to the
// service user would hide a typo that the operator meant as root.
func TestRunAsIsAClosedSet(t *testing.T) {
	if _, err := Normalize(Task{ID: "hello", Expr: "* * * * *", Command: "/bin/echo hi", RunAs: "toor"}); err == nil {
		t.Fatal("an unknown run_as was accepted")
	}
}

// TestARowWithoutATypeIsShell: the migration gives old rows 'shell', and a row
// that reached Normalize without one must mean the same thing.
func TestARowWithoutATypeIsShell(t *testing.T) {
	task, err := Normalize(Task{ID: "hello", Expr: "* * * * *", Command: "/bin/echo hi"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Type != cron.TypeShell || task.Params.Type != "shell" {
		t.Fatalf("type = %q params.type = %q", task.Type, task.Params.Type)
	}
}

// TestATypedTaskNeedsNoCommand: the command column is a shell task's argv, not
// a place to keep a stale line after the type changed.
func TestATypedTaskNeedsNoCommand(t *testing.T) {
	base := t.TempDir()
	task, err := Normalize(Task{
		ID: "nightly", Name: "nightly", Expr: "0 3 * * *", Type: cron.TypeBackup,
		Command: "/bin/echo should-be-cleared",
		Params:  cron.Params{Source: filepath.Join(base, "site"), Dest: filepath.Join(base, "backups")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.Command != "" {
		t.Fatalf("command = %q, want empty for a typed task", task.Command)
	}
	if task.Params.Keep != cron.DefaultKeep {
		t.Fatalf("keep = %d", task.Params.Keep)
	}
}

// TestAURLTaskGetsAnHTTPTimeout: one hour is a backup budget, not an HTTP one.
func TestAURLTaskGetsAnHTTPTimeout(t *testing.T) {
	task, err := Normalize(Task{
		ID: "health", Expr: "*/5 * * * *", Type: cron.TypeURL,
		Params: cron.Params{URL: "https://example.com/health"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.TimeoutSec != 30 {
		t.Fatalf("timeout_sec = %d, want 30", task.TimeoutSec)
	}
	if task.Params.Method != "GET" || task.Params.ExpectStatus != 200 {
		t.Fatalf("params = %+v", task.Params)
	}
}

// TestAURLTaskRefusesALiteralLoopbackOnSave: the same rule the child enforces,
// applied where the operator can still correct it.
func TestAURLTaskRefusesALiteralLoopbackOnSave(t *testing.T) {
	_, err := Normalize(Task{
		ID: "health", Expr: "*/5 * * * *", Type: cron.TypeURL,
		Params: cron.Params{URL: "http://127.0.0.1:8080/"},
	})
	if err == nil {
		t.Fatal("a loopback URL task was accepted")
	}
}
