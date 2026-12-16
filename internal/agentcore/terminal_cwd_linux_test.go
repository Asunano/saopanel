//go:build linux

package agentcore

// End-to-end proof that the requested cwd reaches the PTY child, and that a
// bad cwd is refused before any shell exists.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func openTestTerminalAt(t *testing.T, m *terminalManager, out chan protocol.Frame, id, cwd string) protocol.TerminalOpened {
	t.Helper()
	m.handleOpen(context.Background(), out, protocol.TerminalOpen{ID: id, Cols: 100, Rows: 30, Cwd: cwd})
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

func TestTerminalStartsInRequestedCwd(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}

	opened := openTestTerminalAt(t, m, out, "cwd", dir)
	if opened.Cwd != want {
		t.Fatalf("opened cwd = %q, want %q", opened.Cwd, want)
	}
	m.input("cwd", []byte("pwd\n"))
	got := waitTermOutput(t, out, "cwd", want)
	if got == "" {
		t.Fatal("pwd produced no output")
	}
	m.input("cwd", []byte("exit 0\n"))
	waitTermExit(t, out, "cwd")
}

func TestTerminalAllowsRootCwd(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	opened := openTestTerminalAt(t, m, out, "rootdir", "/")
	if opened.Cwd != "/" {
		t.Fatalf("opened cwd = %q, want /", opened.Cwd)
	}
	m.input("rootdir", []byte("exit 0\n"))
	waitTermExit(t, out, "rootdir")
}

func TestTerminalRefusesInvalidCwdBeforeStartingShell(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, tc := range []struct {
		id, cwd, code string
	}{
		{"relative", "tmp", "terminal_cwd_invalid"},
		{"missing", filepath.Join(t.TempDir(), "nope"), "terminal_cwd_missing"},
		{"file", file, "terminal_cwd_not_directory"},
	} {
		m.handleOpen(context.Background(), out, protocol.TerminalOpen{ID: tc.id, Cwd: tc.cwd})
		select {
		case f := <-out:
			if f.Type != protocol.TypeTerminalError || f.TerminalError == nil ||
				f.TerminalError.Code != tc.code {
				t.Fatalf("%s open = %#v, want %s", tc.id, f, tc.code)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s cwd was not refused", tc.id)
		}
		if m.get(tc.id) != nil {
			t.Fatalf("%s was left registered", tc.id)
		}
	}
}
