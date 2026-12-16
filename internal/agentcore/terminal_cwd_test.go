package agentcore

// The cwd resolver is pure path policy, so its contract is pinned on every OS:
// absolute only, must exist, must be a directory, and "/" is a normal answer
// for the root shell.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func terminalErrCode(err error) string {
	var e *terminalError
	if errors.As(err, &e) {
		return e.Code()
	}
	return ""
}

func TestResolveTerminalCwdAcceptsAbsoluteDirectory(t *testing.T) {
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	got, err := resolveTerminalCwd("  "+dir+"  ", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != want {
		t.Fatalf("cwd = %q, want %q", got, want)
	}

	if got, err := resolveTerminalCwd("/", ""); err != nil || got != "/" {
		t.Fatalf("root cwd = %q/%v, want /", got, err)
	}
}

func TestResolveTerminalCwdFallsBackToSafeWorkdir(t *testing.T) {
	dir := t.TempDir()
	got, err := resolveTerminalCwd("", dir)
	if err != nil {
		t.Fatalf("empty cwd: %v", err)
	}
	if got != dir {
		t.Fatalf("empty cwd = %q, want home %q", got, dir)
	}
}

func TestResolveTerminalCwdRejectsBadPaths(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	cases := []struct {
		name, cwd, code string
	}{
		{"relative", "tmp/www", "terminal_cwd_invalid"},
		{"nul", "/tmp\x00evil", "terminal_cwd_invalid"},
		{"missing", missing, "terminal_cwd_missing"},
		{"file", file, "terminal_cwd_not_directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveTerminalCwd(tc.cwd, "")
			if code := terminalErrCode(err); code != tc.code {
				t.Fatalf("code = %q, want %q (%v)", code, tc.code, err)
			}
		})
	}
}

func TestResolveTerminalCwdResolvesSymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("eval target: %v", err)
	}
	got, err := resolveTerminalCwd(link, "")
	if err != nil {
		t.Fatalf("resolve link: %v", err)
	}
	if got != want {
		t.Fatalf("link cwd = %q, want %q", got, want)
	}
}
