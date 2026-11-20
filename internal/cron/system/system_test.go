package system

// The crond backend: it owns one fenced block in the panel user's crontab, and it
// says no when the host cannot take the work.

import (
	"errors"
	"os"
	"strings"
	"testing"

	cronstore "saopanel/internal/cron/store"
)

func present(string) (string, error) { return "/usr/bin/cron", nil }
func missing(string) (string, error) { return "", os.ErrNotExist }
func found(string) (os.FileInfo, error) {
	return nil, nil
}

// TestAvailableNeedsCrondAndCrontab: both halves, or the backend refuses.
func TestAvailableNeedsCrondAndCrontab(t *testing.T) {
	// crond present, crontab absent: the backend must say which half is missing.
	withCrond := &Backend{LookPath: func(name string) (string, error) {
		if name == "crontab" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/cron", nil
	}, Stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }, CrontabPath: "crontab"}
	if err := withCrond.Available(); err == nil || !strings.Contains(err.Error(), "crontab") {
		t.Fatalf("err = %v, want a crontab complaint", err)
	}
	withoutCrond := &Backend{LookPath: missing, Stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }}
	if err := withoutCrond.Available(); err == nil || !strings.Contains(err.Error(), "no crond") {
		t.Fatalf("err = %v", err)
	}
	both := &Backend{LookPath: present, Stat: found}
	if err := both.Available(); err != nil {
		t.Fatalf("a host with crond and crontab was refused: %v", err)
	}
	_ = missing
}

// TestMergeKeepsTheOperatorsLines: everything outside the block survives, and the
// block itself is replaced whole rather than appended to.
func TestMergeKeepsTheOperatorsLines(t *testing.T) {
	current := "MAILTO=ops@example.com\n" +
		blockStart + "\n0 * * * * /bin/old\n" + blockEnd + "\n" +
		"30 4 * * * /usr/local/bin/theirs\n"
	next := blockStart + "\n*/5 * * * * /bin/new\n" + blockEnd + "\n"
	got := merge(current, next)
	if strings.Contains(got, "/bin/old") {
		t.Fatalf("the old block survived: %q", got)
	}
	if !strings.Contains(got, "MAILTO=ops@example.com") || !strings.Contains(got, "theirs") {
		t.Fatalf("the operator's lines were dropped: %q", got)
	}
	if strings.Count(got, blockStart) != 1 {
		t.Fatalf("the block was duplicated: %q", got)
	}
}

// TestSystemBackendRejectsEvery: @every has no crontab spelling, and the answer is
// a code the caller can act on, not a generic parse error.
func TestSystemBackendRejectsEvery(t *testing.T) {
	_, err := Line(cronstore.Task{ID: "t", Expr: "@every 90s", Command: "/bin/true"})
	if !errors.Is(err, ErrEveryUnsupported) {
		t.Fatalf("err = %v, want ErrEveryUnsupported", err)
	}
}

// TestCrontabSanitizesPercentAndNewline: crontab turns % into a newline before the
// shell sees it, and a real newline ends the entry. Neither may reach the file.
func TestCrontabSanitizesPercentAndNewline(t *testing.T) {
	wrapped := EscapePercent("0 3 * * * /usr/local/bin/saopanel cron run --id t  # 100%")
	if strings.Contains(wrapped, " 100%") || !strings.Contains(wrapped, `100\%`) {
		t.Fatalf("percent was not escaped: %q", wrapped)
	}
	for _, bad := range []string{"/bin/true\nrm -rf /", "/bin/true\rX", "/bin/true\x00"} {
		if _, err := Line(cronstore.Task{ID: "t", Expr: "* * * * *", Command: bad}); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if _, err := Line(cronstore.Task{ID: "t", Expr: "* * * * *",
		Command: "# <<< saopanel managed <<<"}); !errors.Is(err, ErrFenceConflict) {
		t.Fatalf("a fence marker in the command was accepted: %v", err)
	}
	if _, err := Line(cronstore.Task{ID: "has space", Expr: "* * * * *", Command: "/bin/true"}); err == nil {
		t.Fatal("an id with a space was accepted")
	}
	// The entry carries an id, not a command, so a huge command cannot lengthen the
	// line - and the ceiling still holds if that ever changes.
	if _, err := Line(cronstore.Task{ID: "t", Expr: "* * * * *", Command: strings.Repeat("x", MaxLineBytes)}); err != nil {
		t.Fatalf("a long command leaked into the line: %v", err)
	}
	if err := checkLineLength(strings.Repeat("x", MaxLineBytes+1)); err == nil {
		t.Fatal("a line over the 1KB ceiling was accepted")
	}
}

// TestSystemBackendUsesRunWrapper: the entry runs the panel's wrapper with the task
// id, never the task's command. One copy of the command, in the task table.
func TestSystemBackendUsesRunWrapper(t *testing.T) {
	line, err := Line(cronstore.Task{ID: "backup", Expr: "0 3 * * *", Command: "/usr/bin/rm -rf /tmp/x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "/usr/local/bin/saopanel cron run --id backup") {
		t.Fatalf("line = %q", line)
	}
	if strings.Contains(line, "rm -rf") {
		t.Fatalf("the command itself is in the crontab: %q", line)
	}
	if !strings.HasSuffix(strings.TrimSpace(line), "# saopanel:backup") {
		t.Fatalf("no traceability comment: %q", line)
	}
}

// TestBackendSwitchRemovesFence: moving a task off crond has to delete its line,
// not just stop the panel believing it is scheduled.
func TestBackendSwitchRemovesFence(t *testing.T) {
	current := "0 * * * * /usr/local/bin/saopanel cron run --id old  # saopanel:old\n" +
		blockStart + "\n0 3 * * * /usr/local/bin/saopanel cron run --id backup  # saopanel:backup\n" + blockEnd + "\n"
	got := merge(current, "") // no system tasks left
	if strings.Contains(got, "backup") {
		t.Fatalf("the block survived the switch: %q", got)
	}
	if !strings.Contains(got, "cron run --id old") {
		t.Fatalf("the operator's own line was dropped: %q", got)
	}
}

// TestSyncWithoutCrondToleratesAnEmptyList: an internal-only host has no crond.
// Saving an internal task asks the system backend to sync an empty list, and
// that must be a no-op rather than a cron_unavailable error (M2-B).
func TestSyncWithoutCrondToleratesAnEmptyList(t *testing.T) {
	b := &Backend{
		LookPath:    missing,
		Stat:        func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		CrontabPath: "crontab",
	}
	if err := b.Sync(nil); err != nil {
		t.Fatalf("empty sync on a host without crond: %v", err)
	}
}
