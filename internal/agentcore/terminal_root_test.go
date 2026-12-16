//go:build linux

package agentcore

// P9-4: the administrator terminal is a full root shell, not a read-only
// inspection console. This exercises the operations the old systemd sandbox
// blocked: mkdir and file creation outside the packaged state tree, plus the
// effective uid the session really runs as.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func TestPTYCreatesDirectoriesAndFiles(t *testing.T) {
	m := testTerminalManager(t, time.Minute, time.Minute)
	defer m.closeAll("test_done")
	out := make(chan protocol.Frame, 256)
	opened := openTestTerminal(t, m, out, "rootfs")
	if os.Geteuid() == 0 && !opened.Root {
		t.Fatalf("opened = %#v: root agent must report a root shell", opened)
	}

	// A unique path under /tmp: the session starts in the agent's home, and
	// the test must not depend on that home being writable in CI.
	base := filepath.Join(t.TempDir(), "saopanel-root-shell")
	target := filepath.Join(base, "nested", "file.txt")
	cmd := "mkdir -p " + base + "/nested && printf 'hello\\n' > " + target +
		" && printf 'SAOP%s\\n' MKDIR_OK && id -u && printf 'SAOP%s\\n' UID_OK\n"
	m.input("rootfs", []byte(cmd))
	waitTermOutput(t, out, "rootfs", "SAOPMKDIR_OK")

	if info, err := os.Stat(filepath.Dir(target)); err != nil || !info.IsDir() {
		t.Fatalf("mkdir did not create %s: %v", filepath.Dir(target), err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("file was not created: %v", err)
	}
	if strings.TrimSpace(string(data)) != "hello" {
		t.Fatalf("file content = %q", data)
	}
	got := waitTermOutput(t, out, "rootfs", "SAOPUID_OK")
	if os.Geteuid() == 0 && !hasOutputLine(got, "0") {
		t.Fatalf("root shell did not report uid 0: %q", got)
	}
}

// hasOutputLine reports whether one PTY output line is exactly want after
// trimming the CR/LF the terminal adds. The first chunk after a previous marker
// may start with the value itself ("0\r\n"), so matching a literal
// "\r\n0\r\n" is wrong.
func hasOutputLine(text, want string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
