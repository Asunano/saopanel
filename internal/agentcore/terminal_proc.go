package agentcore

// Process helpers for a host terminal: one session id, a process group and the
// escalation ladder that must leave nothing behind. Separated from the session
// object only because both halves were over the file budget together.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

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
