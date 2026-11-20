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
	"errors"
	"os"
	"os/exec"

	cronstore "saopanel/internal/cron/store"
)

// Dir is where crond reads drop-in files. Nothing here writes it.
const Dir = "/etc/cron.d"

// ErrNotWritable is the honest answer for a system task: the host may have crond,
// but this panel is not allowed to give it work.
var ErrNotWritable = errors.New("the panel does not write " + Dir +
	" (ProtectSystem=strict): use the internal backend, or add the entry yourself")

// Backend implements the module's SystemBackend.
type Backend struct {
	// LookPath and Stat are fields so a test can describe a host without one.
	LookPath func(string) (string, error)
	Stat     func(string) (os.FileInfo, error)
}

// New builds the backend against the host.
func New() *Backend {
	return &Backend{LookPath: exec.LookPath, Stat: os.Stat}
}

// Available reports why crond cannot take a task, or nil when it can.
//
// "Can" here means "the host has one", because whether the panel may hand it work
// is a separate answer that Sync gives.
func (b *Backend) Available() error {
	if b.crondPresent() {
		return nil
	}
	return errors.New("no crond on this host (looked for cron, crond and cron.service)")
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

// Sync reports that this backend cannot install anything, with the reason.
func (b *Backend) Sync([]cronstore.Task) error {
	if err := b.Available(); err != nil {
		return err
	}
	return ErrNotWritable
}

// Body renders what a drop-in file would contain. Kept because it is the exact
// text an operator can paste when they decide to add the entry themselves.
func Body(t cronstore.Task) string {
	return "# saopanel task " + t.ID + "\n" + t.Expr + " root " + t.Command + "\n"
}
