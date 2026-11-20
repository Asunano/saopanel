// Package system is the crond backend.
//
// It answers one question, and it answers it honestly: can this host run a task
// through crond? That is a real question with a real answer - a minimal image has
// no crond at all - and the module reports cron_unavailable when it is "no".
//
// What it deliberately does not do is write /etc/cron.d. The panel runs under
// ProtectSystem=strict with a hand-written ReadWritePaths list (M2-A2); adding
// /etc/cron.d to it would hand every future code path in the panel the ability to
// write host configuration, to buy drop-in files that the internal backend makes
// unnecessary. The write path stays closed until something needs it enough to
// justify the permission, and until then a system task is recorded and reported,
// never silently invented as "scheduled".
package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
)

// User is whose crontab this backend owns. The panel's own, never root's: a task
// the panel schedules has no business running with privileges the panel does not
// have, and "write into the default crontab" is a red line.
const User = "saopanel"

// blockStart and blockEnd fence the panel's lines inside that crontab, so an
// operator's own entries survive a rewrite and ours can be replaced whole.
const (
	blockStart = "# >>> saopanel managed: do not edit inside this block >>>"
	blockEnd   = "# <<< saopanel managed <<<"
)

// Backend implements the module's SystemBackend.
type Backend struct {
	// LookPath and Stat are fields so a test can describe a host without one.
	LookPath func(string) (string, error)
	Stat     func(string) (os.FileInfo, error)
	// CrontabPath is the binary that edits a user crontab.
	CrontabPath string
}

// Crontab is the binary name, defaulting to the one on PATH.
func (b *Backend) Crontab() string {
	if b.CrontabPath == "" {
		return "crontab"
	}
	return b.CrontabPath
}

// New builds the backend against the host.
func New() *Backend {
	return &Backend{LookPath: exec.LookPath, Stat: os.Stat, CrontabPath: "crontab"}
}

// Available reports why crond cannot take a task, or nil when it can.
//
// "Can" here means "the host has one", because whether the panel may hand it work
// is a separate answer that Sync gives.
func (b *Backend) Available() error {
	if !b.crondPresent() {
		return errors.New("no crond on this host (looked for cron, crond and cron.service)")
	}
	if _, err := b.LookPath(b.Crontab()); err != nil {
		return errors.New("crontab is not installed, so no user crontab can be written")
	}
	return nil
}

func (b *Backend) crondPresent() bool {
	for _, name := range []string{"cron", "crond"} {
		if _, err := b.LookPath(name); err == nil {
			return true
		}
	}
	for _, unit := range []string{"/lib/systemd/system/cron.service", "/usr/lib/systemd/system/cron.service"} {
		if _, err := b.Stat(unit); err == nil {
			return true
		}
	}
	return false
}

// Sync rewrites the panel user's crontab: one fenced block, replaced whole.
//
// It runs `crontab -u saopanel -` with the new content on stdin. That is the only
// supported way to write a user crontab, and it fails honestly when the sandbox
// forbids it - the panel unit sets NoNewPrivileges, so the setuid crontab binary
// cannot elevate and the answer is "cannot", not "pretend".
func (b *Backend) Sync(tasks []cronstore.Task) error {
	var body strings.Builder
	if len(tasks) > 0 {
		body.WriteString(blockStart + "\n")
		for _, t := range tasks {
			if !t.Enabled {
				continue
			}
			line, err := Line(t)
			if err != nil {
				return err
			}
			body.WriteString(EscapePercent(line) + "\n")
		}
		body.WriteString(blockEnd + "\n")
	}
	// An empty task list removes the block: switching a task from system to
	// internal has to stop crond running it, not just stop the panel saying so.
	current, _ := b.read()
	merged := merge(current, body.String())
	if merged == current {
		// Nothing to add and nothing to remove. This is the common case on a
		// host without crond: an internal task must not fail to save just
		// because the system backend has nothing to write.
		return nil
	}
	// Only a real write needs a real crond.
	if err := b.Available(); err != nil {
		return err
	}

	// Process spawning belongs to the job runner (lint rule 13), so the write goes
	// through it rather than through this package's own exec.
	return jobs.WriteUserCrontab(context.Background(), b.Crontab(), User, merged)
}

// MaxLineBytes bounds one crontab line. crond reads lines into a fixed buffer on
// some builds, and a megabyte-long entry is a way to break it rather than a way to
// schedule something.
const MaxLineBytes = 1024

// ErrEveryUnsupported is "@every has no crontab spelling". The module turns it
// into unsupported_for_backend rather than storing a task that can never fire.
var ErrEveryUnsupported = errors.New("unsupported_for_backend: @every has no crontab spelling")

// ErrFenceConflict is a command or id that would break the block markers.
var ErrFenceConflict = errors.New("the value contains a saopanel fence marker")

// Line renders one crontab entry.
//
// The entry runs the panel's own wrapper, never the task's command: a crontab line
// that carries a command is a second copy of the truth, invisible to the panel,
// which anyone who can write the crontab can change. Carrying an id keeps one copy
// - in the task table - and every crontab run becomes a job, with a timeout, a log
// and a history like everything else.
func Line(t cronstore.Task) (string, error) {
	expr := strings.TrimSpace(t.Expr)
	if strings.HasPrefix(strings.ToLower(expr), "@every") {
		return "", ErrEveryUnsupported
	}
	if err := checkFence(t); err != nil {
		return "", err
	}
	line := expr + " " + runCommand(t.ID) + "  # saopanel:" + t.ID
	if err := checkLineLength(line); err != nil {
		return "", fmt.Errorf("task %s: %w", t.ID, err)
	}
	return line, nil
}

// checkLineLength is the ceiling, kept as its own function because the entry no
// longer carries a command: the length is bounded by construction now, and this
// guard is what makes that true if the shape ever changes.
func checkLineLength(line string) error {
	if len(line) > MaxLineBytes {
		return fmt.Errorf("the crontab line is %d bytes, over %d", len(line), MaxLineBytes)
	}
	return nil
}

// runCommand is the wrapper invocation. The id has already been checked against a
// conservative charset, so there is nothing to quote.
func runCommand(id string) string {
	return CrontabRunner + " cron run --id " + id
}

// CrontabRunner is the binary a crontab entry runs. It is a constant, not a
// setting: a crontab that points somewhere else is a crontab the panel cannot
// reason about.
const CrontabRunner = "/usr/local/bin/saopanel"

// checkFence refuses anything that could end the block early: crontab treats %
// as a newline, and a line containing a marker would make the next rewrite lose
// whatever came after it.
func checkFence(t cronstore.Task) error {
	for _, v := range []string{t.ID, t.Command, t.Expr} {
		if strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("task %s: a value contains a newline or a NUL", t.ID)
		}
		if strings.Contains(v, "saopanel managed") || strings.Contains(v, "# <<< saopanel") {
			return fmt.Errorf("%w (task %s)", ErrFenceConflict, t.ID)
		}
	}
	if strings.ContainsAny(t.ID, " \t%") || t.ID == "" {
		return fmt.Errorf("task id %q cannot be used in a crontab line", t.ID)
	}
	return nil
}

// EscapePercent quotes % for crontab, which turns an unescaped one into a newline
// before the shell ever sees it.
func EscapePercent(s string) string {
	return strings.ReplaceAll(s, "%", "\\%")
}

// read returns the current crontab, empty when there is none.
func (b *Backend) read() (string, error) {
	return jobs.ReadUserCrontab(context.Background(), b.Crontab(), User)
}

// merge keeps everything outside the panel's block and replaces the block.
func merge(current, block string) string {
	start := strings.Index(current, blockStart)
	end := strings.Index(current, blockEnd)
	kept := current
	if start >= 0 && end > start {
		kept = current[:start] + current[end+len(blockEnd):]
	}
	kept = strings.TrimRight(kept, "\n")
	if kept != "" {
		kept += "\n"
	}
	return kept + block
}

// Body renders what a drop-in file would contain. Kept because it is the exact
// text an operator can paste when they decide to add the entry themselves.
func Body(t cronstore.Task) string {
	return "# saopanel task " + t.ID + "\n" + t.Expr + " root " + t.Command + "\n"
}
