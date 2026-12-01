// Package sshdharden is the privileged half of SSH hardening.
//
// The panel never edits /etc/ssh. It sends a typed sec.ssh.harden request over
// the existing agent link; this package renders one managed include, proves the
// result with sshd -t/-T, reloads systemd, and restores the previous files when
// either step fails. There is no shell, no caller-supplied path and no
// authorized_keys write anywhere in this package.
//
//lint:allow-exec sshd -t/-T and systemctl reload with a fixed argv; the agent
//lint:allow-exec resolves the binaries once and never passes a shell or a
//lint:allow-exec request-supplied path.
package sshdharden

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

// Snapshot is one file captured before a write. Host owns both the read and
// the backup write; this package only carries the result into rollback.
type Snapshot struct {
	Path    string
	Existed bool
	Mode    os.FileMode
	Data    []byte
	Backup  string
}

// Host is the privileged execution layer. Every method that mutates /etc/ssh,
// removes a state file or starts sshd/systemctl/ssh-keygen lives in agentcore;
// this package only decides what should happen and validates the result.
type Host interface {
	Snapshot(paths ...string) ([]Snapshot, string, error)
	Restore(snaps []Snapshot) error
	WriteFile(path string, data []byte, mode os.FileMode) error
	Remove(path string) error
	SshdTest(ctx context.Context, sshd, main string) (string, error)
	SshdEffective(ctx context.Context, sshd, main string) (string, error)
	Reload(ctx context.Context, systemctl, unit string) error
	PublicKeyCount(path string) (int, error)
}

// User is the small piece of a passwd entry the public-key check needs.
type User struct {
	Name string
	Home string
	UID  int
}

// Options configures a Manager. Empty strings select the host defaults except
// StateDir, which the agent must supply.
type Options struct {
	Root       string
	StateDir   string
	BackupRoot string
	Sshd       string
	Systemctl  string
	Unit       string
	Hostname   string
	Now        func() time.Time
	Host       Host
	LookPath   func(string) (string, error)
	LookupUser func(string) (User, error)
}

// Manager serialises all SSH hardening work. A second apply while one is in
// flight is refused instead of racing the same file.
type Manager struct {
	opts Options
	mu   sync.Mutex
}

// Error is a coded failure the agent forwards as ToolResult.Code.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }

// New builds a manager. It does not touch the filesystem; a missing sshd or
// config becomes an unavailable answer when an operation is attempted.
func New(o Options) *Manager {
	if o.Root == "" {
		o.Root = "/etc/ssh"
	}
	if o.BackupRoot == "" && o.StateDir != "" {
		o.BackupRoot = filepath.Join(o.StateDir, "backups")
	}
	if o.Sshd == "" {
		o.Sshd = "sshd"
	}
	if o.Systemctl == "" {
		o.Systemctl = "systemctl"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.LookupUser == nil {
		o.LookupUser = lookupUser
	}
	return &Manager{opts: o}
}

func lookupUser(name string) (User, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return User{}, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return User{}, err
	}
	return User{Name: u.Username, Home: u.HomeDir, UID: uid}, nil
}

func (m *Manager) now() time.Time { return m.opts.Now().UTC() }

func (m *Manager) hostname() string {
	if m.opts.Hostname != "" {
		return m.opts.Hostname
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}

// resultError carries the useful plan/result fields on failure so the UI can
// show what was checked even when the operation did not write.
func resultError(code string, msg string, res protocol.SSHHardenResult) error {
	return &resultCoded{code: code, msg: msg, res: res}
}

type resultCoded struct {
	code string
	msg  string
	res  protocol.SSHHardenResult
}

func (e *resultCoded) Error() string { return e.msg }
func (e *resultCoded) Code() string  { return e.code }
func (e *resultCoded) Result() protocol.SSHHardenResult {
	return e.res
}

func asCoded(err error) (string, bool) {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code(), true
	}
	return "", false
}
