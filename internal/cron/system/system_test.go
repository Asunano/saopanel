package system

// The crond backend: it owns one fenced block in the panel user's crontab, and it
// says no when the host cannot take the work.

import (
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

// TestLineRefusesWhatCrontabCannotExpress: @every has no spelling in a crontab,
// and a newline would end the entry and start a command nobody asked for.
func TestLineRefusesWhatCrontabCannotExpress(t *testing.T) {
	if _, err := Line(cronstore.Task{ID: "t", Expr: "@every 90s", Command: "/bin/true"}); err == nil {
		t.Fatal("@every was accepted for crond")
	}
	if _, err := Line(cronstore.Task{ID: "t", Expr: "* * * * *", Command: "/bin/true\nrm -rf /"}); err == nil {
		t.Fatal("a newline in the command was accepted")
	}
	line, err := Line(cronstore.Task{ID: "backup", Expr: "0 3 * * *", Command: "/usr/local/bin/saopanel backup"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "0 3 * * * /usr/local/bin/saopanel backup") ||
		!strings.Contains(line, "# saopanel:backup") {
		t.Fatalf("line = %q", line)
	}
}
