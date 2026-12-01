package agentcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAgentFirewallHostPendingFileIs0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix mode bits")
	}
	host := newAgentFirewallHost(filepath.Join(t.TempDir(), "security", "firewall"))
	id := "0123456789abcdef"
	if err := host.WritePending(id, []byte(`{"version":1}`)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(host.pendingDir, id+".json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %04o", info.Mode().Perm())
	}
	files, err := host.LoadPending()
	if err != nil || len(files) != 1 || files[0].Name != id+".json" {
		t.Fatalf("load = %+v err=%v", files, err)
	}
}

func TestAgentFirewallHostRejectsSymlinkAndInsecureDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink/mode semantics")
	}
	host := newAgentFirewallHost(filepath.Join(t.TempDir(), "security", "firewall"))
	if err := os.MkdirAll(host.pendingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(target, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(host.pendingDir, "0123456789abcdef.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := host.LoadPending(); err == nil {
		t.Fatal("symlink pending file was accepted")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(host.pendingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := host.LoadPending(); err == nil {
		t.Fatal("insecure pending directory was accepted")
	}
}

func TestAgentFirewallHostRunReturnsContextError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 5\n"
	if err := os.WriteFile(filepath.Join(bin, "ufw"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	host := newAgentFirewallHost(filepath.Join(t.TempDir(), "security", "firewall"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := host.Run(ctx, []string{"ufw", "status"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentFirewallHostAllowsOnlyFixedBinaries(t *testing.T) {
	host := newAgentFirewallHost(t.TempDir())
	if _, err := host.Run(context.Background(), []string{"sh", "-c", "true"}); err == nil ||
		!strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("err = %v", err)
	}
}
