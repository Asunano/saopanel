//go:build linux

package agentcore

import (
	"context"
	"errors"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func testTerminalManager(t *testing.T, idle, lifetime time.Duration) *terminalManager {
	t.Helper()
	return newTerminalManager(Options{
		TerminalShell: "/bin/sh", TerminalMax: 2,
		TerminalIdle: idle, TerminalLifetime: lifetime,
	})
}

func openTestTerminal(t *testing.T, m *terminalManager, out chan protocol.Frame, id string) protocol.TerminalOpened {
	t.Helper()
	m.handleOpen(context.Background(), out, protocol.TerminalOpen{ID: id, Cols: 100, Rows: 30})
	for {
		select {
		case f := <-out:
			if f.Type == protocol.TypeTerminalError {
				t.Fatalf("open %s: %s", id, f.TerminalError.Msg)
			}
			if f.Type == protocol.TypeTerminalOpened && f.TerminalOpened != nil {
				return *f.TerminalOpened
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("terminal %s did not open", id)
		}
	}
}

func waitTermOutput(t *testing.T, out chan protocol.Frame, id, marker string) string {
	t.Helper()
	var got strings.Builder
	deadline := time.After(8 * time.Second)
	for {
		select {
		case f := <-out:
			if f.Type == protocol.TypeTerminalOutput && f.TerminalOutput != nil && f.TerminalOutput.ID == id {
				got.Write(f.TerminalOutput.Data)
				if strings.Contains(got.String(), marker) {
					return got.String()
				}
			}
			if f.Type == protocol.TypeTerminalExit && f.TerminalExit != nil && f.TerminalExit.ID == id {
				t.Fatalf("terminal exited before %q: %#v", marker, f.TerminalExit)
			}
		case <-deadline:
			t.Fatalf("no %q in terminal output; got %q", marker, got.String())
		}
	}
}

func waitTermExit(t *testing.T, out chan protocol.Frame, id string) protocol.TerminalExit {
	t.Helper()
	// A timer-driven shutdown escalates SIGHUP -> SIGTERM -> SIGKILL with
	// 2+3+2 seconds of grace before the exit frame is sent, and a lifetime
	// expiry fires up to 1.5 seconds into the test: 8 seconds could expire
	// before the session's cleanup finished. 12 seconds covers the product's
	// worst-case cleanup without touching it.
	deadline := time.After(12 * time.Second)
	for {
		select {
		case f := <-out:
			if f.Type == protocol.TypeTerminalExit && f.TerminalExit != nil && f.TerminalExit.ID == id {
				return *f.TerminalExit
			}
		case <-deadline:
			t.Fatalf("terminal %s did not exit", id)
		}
	}
}

func TestPTYEchoPwdAndExit(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	opened := openTestTerminal(t, m, out, "e2e")
	// Production runs the agent as root, but the suite must also pass as an
	// unprivileged user (local dev, CI): the session reports whoever opened it.
	wantRoot := os.Geteuid() == 0
	if opened.Root != wantRoot || opened.Shell != "/bin/sh" {
		t.Fatalf("opened = %#v, want root=%v shell=/bin/sh", opened, wantRoot)
	}
	if !wantRoot {
		account, err := user.Current()
		if err != nil {
			t.Fatalf("current user: %v", err)
		}
		if opened.User != account.Username {
			t.Fatalf("opened user = %q, want %q", opened.User, account.Username)
		}
	}
	term := m.get("e2e")
	if term == nil {
		t.Fatal("terminal is not registered")
	}

	m.input("e2e", []byte("echo SAOP_TERM_E2E\n"))
	waitTermOutput(t, out, "e2e", "SAOP_TERM_E2E")

	m.input("e2e", []byte("pwd\n"))
	got := waitTermOutput(t, out, "e2e", term.dir)
	if !strings.Contains(got, term.dir) {
		t.Fatalf("pwd output = %q, want %q", got, term.dir)
	}

	m.input("e2e", []byte("exit 7\n"))
	exit := waitTermExit(t, out, "e2e")
	if exit.Code != 7 {
		t.Fatalf("exit code = %d, want 7", exit.Code)
	}
	if term.cmd.ProcessState == nil {
		t.Fatal("terminal child was not reaped")
	}
}

func TestPTYDoesNotInheritAgentSecretEnvironment(t *testing.T) {
	t.Setenv("SAOPANEL_TERMINAL_SECRET", "must-not-leak")
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "env")
	m.input("env", []byte("env\n"))
	got := waitTermOutput(t, out, "env", "TERM_PROGRAM=saopanel")
	if strings.Contains(got, "must-not-leak") || strings.Contains(got, "SAOPANEL_TERMINAL_SECRET") {
		t.Fatalf("agent environment leaked into PTY: %q", got)
	}
}

func TestTerminalLimitAndIdleTimer(t *testing.T) {
	m := testTerminalManager(t, 200*time.Millisecond, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "one")
	openTestTerminal(t, m, out, "two")
	m.handleOpen(context.Background(), out, protocol.TerminalOpen{ID: "three"})
	select {
	case f := <-out:
		if f.Type != protocol.TypeTerminalError || f.TerminalError.Code != "terminal_limit" {
			t.Fatalf("third open = %#v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("third terminal was not refused")
	}
	exit := waitTermExit(t, out, "one")
	if exit.Reason != "idle_timeout" {
		t.Fatalf("idle exit = %#v", exit)
	}
}

func TestTerminalCloseKillsProcessGroup(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "group")
	term := m.get("group")
	if term == nil {
		t.Fatal("terminal is not registered")
	}
	pid := term.cmd.Process.Pid
	m.input("group", []byte("sleep 1000\n"))
	time.Sleep(100 * time.Millisecond)
	m.close("group", "test_close")
	waitTermExit(t, out, "group")

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pid, 0); errors.Is(err, syscall.ESRCH) {
			if term.cmd.ProcessState == nil {
				t.Fatal("terminal child was not reaped")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process group %d still exists after close", pid)
}

// residualPIDs finds processes whose argv still contains marker. It scans
// /proc instead of trusting one pgid, so a background job that job control
// moved into its own group cannot be missed.
func residualPIDs(marker string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil || len(raw) == 0 {
			continue
		}
		if strings.Contains(strings.ReplaceAll(string(raw), "\x00", " "), marker) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func pumpTermInput(m *terminalManager, id string, every time.Duration, stop <-chan struct{}) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			m.input(id, []byte(" "))
		}
	}
}

func TestTerminalIdleTimerCleansProcessGroup(t *testing.T) {
	m := testTerminalManager(t, 500*time.Millisecond, 10*time.Second)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "idle")
	term := m.get("idle")
	if term == nil {
		t.Fatal("terminal is not registered")
	}
	const marker = "98761"
	m.input("idle", []byte("sleep "+marker+" &\n"))
	waitTermOutput(t, out, "idle", marker)

	exit := waitTermExit(t, out, "idle")
	if exit.Reason != "idle_timeout" {
		t.Fatalf("idle exit = %#v", exit)
	}
	if pids := residualPIDs(marker); len(pids) != 0 {
		t.Fatalf("background child survived the idle timer: pids %v", pids)
	}
	if term.cmd.ProcessState == nil {
		t.Fatal("terminal child was not reaped")
	}
}

func TestTerminalLifetimeTimerExpiresDespiteActivity(t *testing.T) {
	idle, lifetime := 400*time.Millisecond, 1500*time.Millisecond
	m := testTerminalManager(t, idle, lifetime)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "life")
	term := m.get("life")
	if term == nil {
		t.Fatal("terminal is not registered")
	}
	const marker = "98762"
	m.input("life", []byte("sleep "+marker+" &\n"))
	waitTermOutput(t, out, "life", marker)

	stop := make(chan struct{})
	go pumpTermInput(m, "life", 120*time.Millisecond, stop)
	start := time.Now()
	exit := waitTermExit(t, out, "life")
	close(stop)
	if exit.Reason != "lifetime_timeout" {
		t.Fatalf("lifetime exit = %#v", exit)
	}
	if elapsed := time.Since(start); elapsed < time.Second {
		t.Fatalf("lifetime fired at %v while the idle window was only %v", elapsed, idle)
	}
	if pids := residualPIDs(marker); len(pids) != 0 {
		t.Fatalf("background child survived the lifetime timer: pids %v", pids)
	}
	if term.cmd.ProcessState == nil {
		t.Fatal("terminal child was not reaped")
	}
}

func TestTerminalActivityResetsIdleTimer(t *testing.T) {
	idle := 400 * time.Millisecond
	m := testTerminalManager(t, idle, 10*time.Second)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	openTestTerminal(t, m, out, "act")

	stop := make(chan struct{})
	go func() {
		time.Sleep(1200 * time.Millisecond)
		close(stop)
	}()
	go pumpTermInput(m, "act", 150*time.Millisecond, stop)

	start := time.Now()
	exit := waitTermExit(t, out, "act")
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("idle fired at %v while input was still active (idle %v)", elapsed, idle)
	}
	if exit.Reason != "idle_timeout" {
		t.Fatalf("exit after activity stopped = %#v, want idle_timeout", exit)
	}
}
