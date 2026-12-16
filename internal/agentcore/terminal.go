package agentcore

// Interactive terminals are not jobs. A job is a fixed argv that exits; a
// terminal is one PTY plus a shell process group that lives until the user,
// the idle timer, the lifetime timer or the panel link ends it. The panel only
// sends raw bytes after open, never a command line.

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

const (
	defaultTerminalMax      = 2
	defaultTerminalIdle     = 10 * time.Minute
	defaultTerminalLifetime = 30 * time.Minute

	// envTerminalIdle and envTerminalLifetime shorten the two timers for a
	// test rig or a lab node. Production keeps the defaults above; an invalid,
	// zero or negative value is ignored so a typo can never disable
	// enforcement.
	envTerminalIdle     = "SAOPANEL_TERMINAL_IDLE"
	envTerminalLifetime = "SAOPANEL_TERMINAL_LIFETIME"
)

var terminalIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type terminalManager struct {
	shell    string
	max      int
	idle     time.Duration
	lifetime time.Duration
	// exec is the Docker client a container terminal needs. Nil means the
	// agent has no Docker wiring, and a container session is refused instead of
	// silently becoming a host shell.
	exec execRunner

	mu   sync.Mutex
	live map[string]*agentTerminal
}

func newTerminalManager(o Options) *terminalManager {
	shell := o.TerminalShell
	if shell == "" {
		shell = os.Getenv("SAOPANEL_TERMINAL_SHELL")
	}
	if shell == "" {
		shell = defaultShell()
	}
	max := o.TerminalMax
	if max <= 0 {
		max = defaultTerminalMax
	}
	idle := terminalDuration(o.TerminalIdle, envTerminalIdle, defaultTerminalIdle)
	lifetime := terminalDuration(o.TerminalLifetime, envTerminalLifetime, defaultTerminalLifetime)
	return &terminalManager{
		shell: shell, max: max, idle: idle, lifetime: lifetime,
		live: make(map[string]*agentTerminal),
	}
}

// terminalDuration applies the precedence explicit option > environment >
// production default. Only a positive, parseable duration is accepted; every
// other input falls through so the hard limits stay in force.
func terminalDuration(explicit time.Duration, env string, fallback time.Duration) time.Duration {
	if explicit > 0 {
		return explicit
	}
	if raw := strings.TrimSpace(os.Getenv(env)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

func (m *terminalManager) handleOpen(ctx context.Context, out chan<- protocol.Frame, req protocol.TerminalOpen) {
	if !terminalIDRE.MatchString(req.ID) {
		sendFrame(ctx, out, terminalErrorFrame(req.ID, "terminal_invalid_id", "invalid terminal id"))
		return
	}
	cols, rows := terminalSize(req.Cols, req.Rows)

	m.mu.Lock()
	if _, dup := m.live[req.ID]; dup {
		m.mu.Unlock()
		sendFrame(ctx, out, terminalErrorFrame(req.ID, "terminal_duplicate", "terminal id is already live"))
		return
	}
	if len(m.live) >= m.max {
		m.mu.Unlock()
		sendFrame(ctx, out, terminalErrorFrame(req.ID, "terminal_limit", "this node already has the maximum number of terminals"))
		return
	}
	// Reserve the slot while the PTY starts so two simultaneous opens cannot
	// both pass the limit check.
	t := &agentTerminal{
		id: req.ID, out: out, ctx: ctx, shell: m.shell,
		target: strings.TrimSpace(req.Target), shellReq: req.Shell,
		cwd:  strings.TrimSpace(req.Cwd),
		cols: cols, rows: rows, started: time.Now(),
		idle: m.idle, lifetime: m.lifetime,
		manager: m, activity: make(chan struct{}, 1),
		done: make(chan struct{}), waitDone: make(chan struct{}),
		streamDone: make(chan struct{}),
		input:      make(chan []byte, 64),
	}
	m.live[req.ID] = t
	m.mu.Unlock()

	if err := t.start(); err != nil {
		m.remove(req.ID)
		sendFrame(ctx, out, terminalErrorFrame(req.ID, terminalErrorCode(err), err.Error()))
		return
	}
	sendFrame(ctx, out, protocol.Frame{Type: protocol.TypeTerminalOpened, ID: req.ID,
		TerminalOpened: &protocol.TerminalOpened{
			ID: req.ID, User: t.user, Root: t.root, Shell: t.shellName,
			Cols: cols, Rows: rows, Target: t.target, Cwd: t.dir,
		}})
	rt.Go("agent.terminal."+req.ID, func(context.Context) { t.run() })
}

func (m *terminalManager) input(id string, data []byte) {
	if len(data) == 0 {
		return
	}
	t := m.get(id)
	if t == nil {
		return
	}
	select {
	case t.input <- append([]byte(nil), data...):
		t.touch()
	default:
		t.shutdown("input_backpressure")
	}
}

func (m *terminalManager) resize(id string, cols, rows uint16) {
	t := m.get(id)
	if t == nil {
		return
	}
	cols, rows = terminalSize(cols, rows)
	if err := t.resize(cols, rows); err == nil {
		t.mu.Lock()
		t.cols, t.rows = cols, rows
		t.mu.Unlock()
		t.touch()
	}
}

func (m *terminalManager) close(id, reason string) {
	if t := m.get(id); t != nil {
		t.shutdown(reason)
	}
}

func (m *terminalManager) closeAll(reason string) {
	m.mu.Lock()
	all := make([]*agentTerminal, 0, len(m.live))
	for _, t := range m.live {
		all = append(all, t)
	}
	m.mu.Unlock()
	for _, t := range all {
		t.shutdown(reason)
	}
}

func (m *terminalManager) get(id string) *agentTerminal {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[id]
}

func (m *terminalManager) remove(id string) {
	m.mu.Lock()
	delete(m.live, id)
	m.mu.Unlock()
}

func (a *Agent) handleTerminalOpen(ctx context.Context, out chan<- protocol.Frame, req protocol.TerminalOpen) {
	rt.Go("agent.terminal.open", func(context.Context) {
		a.terminals.handleOpen(ctx, out, req)
	})
}

func terminalErrorFrame(id, code, msg string) protocol.Frame {
	return protocol.Frame{Type: protocol.TypeTerminalError, ID: id,
		TerminalError: &protocol.TerminalError{ID: id, Code: code, Msg: msg}}
}

func terminalSize(cols, rows uint16) (uint16, uint16) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 300 {
		rows = 300
	}
	return cols, rows
}

func terminalErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if c, ok := err.(interface{ Code() string }); ok {
		return c.Code()
	}
	return "terminal_open_failed"
}

func defaultShell() string {
	if fi, err := os.Stat("/bin/bash"); err == nil && fi.Mode().IsRegular() {
		return "/bin/bash"
	}
	return "/bin/sh"
}

func validateShell(shell string) error {
	if shell != "/bin/sh" && shell != "/bin/bash" &&
		shell != "/usr/bin/sh" && shell != "/usr/bin/bash" {
		return fmt.Errorf("terminal shell %q is not an allowed sh/bash path", shell)
	}
	fi, err := os.Stat(shell)
	if err != nil {
		return fmt.Errorf("terminal shell %s: %w", shell, err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("terminal shell %s is not executable", shell)
	}
	return nil
}
