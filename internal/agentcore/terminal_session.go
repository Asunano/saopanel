package agentcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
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

	ptmx *os.File
	cmd  *exec.Cmd

	cols, rows uint16
	idle       time.Duration
	lifetime   time.Duration
	started    time.Time
	activity   chan struct{}
	input      chan []byte

	done     chan struct{}
	waitDone chan struct{}
	closeOne sync.Once
	doneOne  sync.Once
	exitOne  sync.Once
	cleanOne sync.Once

	mu           sync.Mutex
	lastActivity time.Time
	reason       string
}

func (t *agentTerminal) start() error {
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
	dir, err := safeWorkdir(t.home)
	if err != nil {
		return codedTerminalError("terminal_no_workdir", err.Error())
	}
	t.dir = dir
	env := terminalEnv(t.user, t.home, t.shell, dir)
	ptmx, cmd, err := startPTY(t.shell, dir, env, t.cols, t.rows)
	if err != nil {
		return codedTerminalError("terminal_pty_failed", err.Error())
	}
	t.ptmx, t.cmd = ptmx, cmd
	t.touch()
	return nil
}

func (t *agentTerminal) run() {
	rt.Go("agent.terminal.read."+t.id, func(context.Context) { t.readLoop() })
	rt.Go("agent.terminal.write."+t.id, func(context.Context) { t.writeLoop() })
	rt.Go("agent.terminal.life."+t.id, func(context.Context) { t.lifecycle() })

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
		n, err := t.ptmx.Read(buf)
		if n > 0 {
			t.touch()
			sendFrame(t.ctx, t.out, protocol.Frame{Type: protocol.TypeTerminalOutput, ID: t.id,
				TerminalOutput: &protocol.TerminalOutput{ID: t.id, Data: append([]byte(nil), buf[:n]...)}})
		}
		if err != nil {
			return
		}
	}
}

func (t *agentTerminal) writeLoop() {
	for {
		select {
		case <-t.done:
			return
		case data := <-t.input:
			if _, err := t.ptmx.Write(data); err != nil {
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
		if t.ptmx != nil {
			_ = t.ptmx.Close()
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

// signalSession covers the whole terminal session, not only the shell's
// process group. An interactive shell with job control puts every job in its
// own group, so kill(-shellpid) would leave `sleep 1000 &` behind. creack/pty
// starts the shell with setsid(), so the shell pid is the session id and every
// descendant inherits it.
func signalSession(sid int, sig syscall.Signal) {
	_ = syscall.Kill(-sid, sig)
	for _, pid := range sessionPIDs(sid) {
		_ = syscall.Kill(pid, sig)
	}
}

// waitGone waits until the shell has been reaped and no process from its
// session remains. Waiting on the session is what makes an escalated signal
// reach a child that outlived the shell's own process group.
func waitGone(waitDone <-chan struct{}, sid int, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for {
		if shellReaped(waitDone) && len(sessionPIDs(sid)) == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func shellReaped(waitDone <-chan struct{}) bool {
	select {
	case <-waitDone:
		return true
	default:
		return false
	}
}

// sessionPIDs lists the live processes whose session id is sid, excluding the
// session leader itself. /proc/<pid>/stat field 6 is the session id; comm is
// field 2 in parentheses and may contain spaces, so scanning starts after the
// last ')'.
func sessionPIDs(sid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == sid {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		if procSessionID(string(raw)) == sid {
			pids = append(pids, pid)
		}
	}
	return pids
}

func procSessionID(stat string) int {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 4 {
		return 0
	}
	sid, _ := strconv.Atoi(fields[3])
	return sid
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if code := exit.ExitCode(); code >= 0 {
			return code
		}
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
	}
	return 1
}

func safeWorkdir(home string) (string, error) {
	for _, dir := range []string{home, "/var/tmp", "/tmp"} {
		if dir == "" || dir == "/" || !filepath.IsAbs(dir) {
			continue
		}
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir, nil
		}
	}
	return "", fmt.Errorf("no safe working directory found (home %q)", home)
}

// terminalEnv is an allowlist. The agent's environment can contain the node
// token, SAOPANEL_* secrets and credentials for packaged services; none of it
// belongs in an interactive shell.
func terminalEnv(user, home, shell, dir string) []string {
	return []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"HOME=" + home,
		"USER=" + user,
		"LOGNAME=" + user,
		"SHELL=" + shell,
		"PWD=" + dir,
		"TERM_PROGRAM=saopanel",
	}
}
