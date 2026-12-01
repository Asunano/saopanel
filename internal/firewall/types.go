// Package firewall is the privileged v1 firewall write surface.
//
// It manages only ufw rules whose comment is exactly saopanel:<16 hex>. It
// never enables, disables or flushes ufw and never deletes an unmarked rule.
// The panel decides what to ask for; this package validates the closed rule
// shape, schedules a 60-second reversible window, executes fixed argv through
// the agent host, and rolls back a rule when the local TCP guard fails.
package firewall

import (
	"context"
	"net"
	"os"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

const (
	// UndoWindow is the delay between scheduling and the ufw write.
	UndoWindow = 60 * time.Second
	// MaxGuardPorts bounds the local TCP checks after a write.
	MaxGuardPorts = 8
)

// Error is a coded failure the agent forwards as ToolResult.Code and the panel
// maps to an HTTP status.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }

// ExecResult is one fixed-argv process run. ExitCode is the child's status;
// a non-zero status is a result, not a transport error.
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// PendingFile is one persisted change record. The agent host owns the file
// path and 0600 mode; this package only names the file by change id.
type PendingFile struct {
	Name string
	Data []byte
}

// Host is the agent's privileged adapter. Every os/exec, net.Dial and state
// file write lives in internal/agentcore; this package never starts a process
// or writes a file itself.
type Host interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, argv []string) (ExecResult, error)
	Dial(ctx context.Context, network, address string) (net.Conn, error)
	LoadPending() ([]PendingFile, error)
	WritePending(name string, data []byte) error
}

// Options configures a Manager. Tests inject a fake Host, clock and hostname.
type Options struct {
	Host       Host
	Now        func() time.Time
	Hostname   string
	UndoWindow time.Duration
}

// Manager serialises inspect/plan/schedule/apply/cancel/undo. There is at most
// one pending or applying change at a time.
type Manager struct {
	opts Options
	mu   sync.Mutex

	loaded   bool
	changes  map[string]protocol.FirewallChange
	warnings []string
}

// New builds a manager. It does not touch the host until an operation or
// Resume is called.
func New(o Options) *Manager {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.UndoWindow <= 0 {
		o.UndoWindow = UndoWindow
	}
	if o.Hostname == "" {
		if name, err := os.Hostname(); err == nil {
			o.Hostname = name
		}
	}
	if o.Hostname == "" {
		o.Hostname = "unknown"
	}
	return &Manager{
		opts:    o,
		changes: map[string]protocol.FirewallChange{},
	}
}

func (m *Manager) now() time.Time { return m.opts.Now().UTC() }

func errorCode(err error) string {
	if coded, ok := err.(interface{ Code() string }); ok {
		return coded.Code()
	}
	return protocol.CodeFirewallUnavailable
}
