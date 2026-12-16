package agentcore

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/user"
	"sync"
	"syscall"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

const (
	terminalChunk  = 32 * 1024
	hangupGrace    = 2 * time.Second
	terminateGrace = 3 * time.Second
	killGrace      = 2 * time.Second
)

type terminalError struct {
	code string
	msg  string
}

func (e *terminalError) Error() string { return e.msg }
func (e *terminalError) Code() string  { return e.code }

func codedTerminalError(code, msg string) error {
	return &terminalError{code: code, msg: msg}
}

// agentTerminal is one PTY child. It owns a process group, not just a process:
// a shell that starts `sleep 1000` must lose the whole group on close.
type agentTerminal struct {
	id        string
	out       chan<- protocol.Frame
	ctx       context.Context
	manager   *terminalManager
	shell     string
	shellName string
	user      string
	root      bool
	home      string
	dir       string

	// io is the byte stream of the session: a host PTY or the hijacked Docker
	// exec stream. ptmx is only set for a host session, where it is also io.
	io   io.ReadWriteCloser
	ptmx *os.File
	cmd  *exec.Cmd
	exec *containerExec

	// target/shellReq/cwd come from the open frame; empty target means a host
	// shell, and empty cwd keeps the agent's safe workdir.
	target     string
	shellReq   string
	cwd        string
	streamDone chan struct{}

	cols, rows uint16
	idle       time.Duration
	lifetime   time.Duration
	started    time.Time
	activity   chan struct{}
	input      chan []byte

	done      chan struct{}
	waitDone  chan struct{}
	closeOne  sync.Once
	doneOne   sync.Once
	streamOne sync.Once
	exitOne   sync.Once
	cleanOne  sync.Once

	mu           sync.Mutex
	lastActivity time.Time
	reason       string
}

func (t *agentTerminal) start() error {
	if t.target != "" {
		return t.startContainer()
	}
	if err := validateShell(t.shell); err != nil {
		return codedTerminalError("terminal_shell_invalid", err.Error())
	}
	t.shellName = t.shell
	t.root = os.Geteuid() == 0
	if t.root {
		t.user, t.home = "root", "/root"
	} else {
		u, err := user.Current()
		if err != nil {
			return codedTerminalError("terminal_user_unknown", "cannot resolve the current user: "+err.Error())
		}
		t.user, t.home = u.Username, u.HomeDir
	}
	dir, err := resolveTerminalCwd(t.cwd, t.home)
	if err != nil {
		return err
	}
	t.dir = dir
	env := terminalEnv(t.user, t.home, t.shell, dir)
	ptmx, cmd, err := startPTY(t.shell, dir, env, t.cols, t.rows)
	if err != nil {
		return codedTerminalError("terminal_pty_failed", err.Error())
	}
	t.ptmx, t.cmd, t.io = ptmx, cmd, ptmx
	t.touch()
	return nil
}

func (t *agentTerminal) run() {
	rt.Go("agent.terminal.read."+t.id, func(context.Context) { t.readLoop() })
	rt.Go("agent.terminal.write."+t.id, func(context.Context) { t.writeLoop() })
	rt.Go("agent.terminal.life."+t.id, func(context.Context) { t.lifecycle() })

	if t.exec != nil {
		code := t.waitContainer()
		close(t.waitDone)
		t.cleanup()
		t.finish(t.reasonOr("container_exit"), code)
		return
	}

	err := t.cmd.Wait()
	close(t.waitDone)
	// The shell may leave background jobs behind, and a timer-driven shutdown
	// may still be signalling them. Cleanup is idempotent and blocks until it
	// finishes, so the exit frame means "nothing from this session is left".
	t.cleanup()
	code := exitCode(err)
	t.finish(t.reasonOr("shell_exit"), code)
}

func (t *agentTerminal) readLoop() {
	buf := make([]byte, terminalChunk)
	for {
		n, err := t.io.Read(buf)
		if n > 0 {
			t.touch()
			sendFrame(t.ctx, t.out, protocol.Frame{Type: protocol.TypeTerminalOutput, ID: t.id,
				TerminalOutput: &protocol.TerminalOutput{ID: t.id, Data: append([]byte(nil), buf[:n]...)}})
		}
		if err != nil {
			// A container session ends when its exec stream ends, so the run
			// loop needs this signal; a host session also waits on cmd.Wait, and
			// closing twice would panic.
			if t.exec != nil {
				t.closeStreamOnce()
			}
			return
		}
	}
}

func (t *agentTerminal) closeStreamOnce() {
	t.streamOne.Do(func() { close(t.streamDone) })
}

func (t *agentTerminal) writeLoop() {
	for {
		select {
		case <-t.done:
			return
		case data := <-t.input:
			if _, err := t.io.Write(data); err != nil {
				t.shutdown("pty_write_failed")
				return
			}
			t.touch()
		}
	}
}

func (t *agentTerminal) lifecycle() {
	idle := time.NewTimer(t.idle)
	total := time.NewTimer(t.lifetime)
	defer idle.Stop()
	defer total.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-t.activity:
			resetTimer(idle, t.idle)
		case <-idle.C:
			t.shutdown("idle_timeout")
			return
		case <-total.C:
			t.shutdown("lifetime_timeout")
			return
		}
	}
}

func (t *agentTerminal) touch() {
	now := time.Now()
	t.mu.Lock()
	t.lastActivity = now
	t.mu.Unlock()
	select {
	case t.activity <- struct{}{}:
	default:
	}
}

// shutdown closes the stream exactly once and then hangs up the session in
// escalating order. cmd.Wait still runs in run(), so the child is reaped even
// when a signal is ignored.
func (t *agentTerminal) shutdown(reason string) {
	t.closeOne.Do(func() {
		t.mu.Lock()
		if t.reason == "" {
			t.reason = reason
		}
		t.mu.Unlock()
		t.doneOne.Do(func() { close(t.done) })
		rt.Go("agent.terminal.stop."+t.id, func(context.Context) { t.cleanup() })
	})
}

// cleanup runs exactly once even when run() and a timer both call it. A second
// caller blocks until the first sweep finishes.
func (t *agentTerminal) cleanup() {
	t.cleanOne.Do(func() { t.terminate() })
}

func (t *agentTerminal) terminate() {
	if t.exec != nil {
		// Closing the hijacked stream is how a Docker exec is ended; the daemon
		// then hangs up the process inside the container.
		if t.io != nil {
			_ = t.io.Close()
		}
		return
	}
	if t.cmd == nil || t.cmd.Process == nil {
		return
	}
	sid := t.cmd.Process.Pid
	steps := []struct {
		sig    syscall.Signal
		budget time.Duration
	}{
		{syscall.SIGHUP, hangupGrace},
		{syscall.SIGTERM, terminateGrace},
		{syscall.SIGKILL, killGrace},
	}
	for _, step := range steps {
		// A normal `exit` leaves no members, and the shell pid could in
		// principle be reused; do not signal a group we no longer own.
		if shellReaped(t.waitDone) && len(sessionPIDs(sid)) == 0 {
			return
		}
		signalSession(sid, step.sig)
		if waitGone(t.waitDone, sid, step.budget) {
			return
		}
	}
}

func (t *agentTerminal) finish(reason string, code int) {
	t.exitOne.Do(func() {
		t.doneOne.Do(func() { close(t.done) })
		if t.io != nil {
			_ = t.io.Close()
		}
		t.manager.remove(t.id)
		sendFrame(t.ctx, t.out, protocol.Frame{Type: protocol.TypeTerminalExit, ID: t.id,
			TerminalExit: &protocol.TerminalExit{ID: t.id, Code: code, Reason: reason}})
	})
}

func (t *agentTerminal) reasonOr(fallback string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.reason != "" {
		return t.reason
	}
	return fallback
}
