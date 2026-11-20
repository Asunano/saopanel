package cronstore

import "testing"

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
