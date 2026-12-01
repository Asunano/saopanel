package sshdharden

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

type fakeRunner struct {
	mu  sync.Mutex
	fn  func(string, []string) (string, error)
	log []string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	f.log = append(f.log, strings.Join(append([]string{name}, args...), " "))
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(name, args)
	}
	return fakeHost(name, args)
}

func (f *fakeRunner) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

type fixture struct {
	root   string
	state  string
	home   string
	main   string
	runner *fakeRunner
	host   *testHost
	now    time.Time
	mgr    *Manager
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		root:   t.TempDir(),
		state:  t.TempDir(),
		home:   t.TempDir(),
		now:    time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
		runner: &fakeRunner{},
	}
	f.main = filepath.Join(f.root, "sshd_config")
	writeTestFile(t, f.main, `# test
Port 22
PermitRootLogin yes
PasswordAuthentication yes
`, 0o644)
	sshDir := filepath.Join(f.home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(make([]byte, 51)) + " test@example"
	writeTestFile(t, filepath.Join(sshDir, "authorized_keys"), key+"\n", 0o600)
	f.host = &testHost{runner: f.runner, backupRoot: filepath.Join(f.state, "backups")}

	f.mgr = New(Options{
		Root: f.root, StateDir: f.state, Unit: "ssh.service",
		Hostname: "test-host", Now: func() time.Time { return f.now },
		Host: f.host,
		LookPath: func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		},
		LookupUser: func(name string) (User, error) {
			if name != "deploy" {
				return User{}, errors.New("no such user")
			}
			return User{Name: "deploy", Home: f.home, UID: testUID()}, nil
		},
	})
	return f
}

// testHost mirrors the agentcore privileged host with local files so the pure
// planner can be tested without a real sshd or systemd.
type testHost struct {
	runner     *fakeRunner
	backupRoot string
}

func (h *testHost) Snapshot(paths ...string) ([]Snapshot, string, error) {
	if err := os.MkdirAll(h.backupRoot, 0o700); err != nil {
		return nil, "", err
	}
	dir, err := os.MkdirTemp(h.backupRoot, "ssh-test-")
	if err != nil {
		return nil, "", err
	}
	var out []Snapshot
	for i, path := range paths {
		snap := Snapshot{Path: path}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			out = append(out, snap)
			continue
		}
		if err != nil {
			return nil, "", err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		snap.Existed = true
		snap.Mode = info.Mode().Perm()
		snap.Data = data
		snap.Backup = filepath.Join(dir, fmt.Sprintf("%03d-%s", i, filepath.Base(path)))
		if err := os.WriteFile(snap.Backup, data, 0o600); err != nil {
			return nil, "", err
		}
		out = append(out, snap)
	}
	return out, dir, nil
}

func (h *testHost) Restore(snaps []Snapshot) error {
	for _, snap := range snaps {
		if snap.Existed {
			if err := os.WriteFile(snap.Path, snap.Data, snap.Mode); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(snap.Path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (h *testHost) WriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, mode)
}

func (h *testHost) Remove(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (h *testHost) SshdTest(ctx context.Context, sshd, main string) (string, error) {
	return h.runner.Run(ctx, sshd, "-t", "-f", main)
}

func (h *testHost) SshdEffective(ctx context.Context, sshd, main string) (string, error) {
	return h.runner.Run(ctx, sshd, "-T", "-f", main)
}

func (h *testHost) Reload(ctx context.Context, systemctl, unit string) error {
	_, err := h.runner.Run(ctx, systemctl, "reload", unit)
	return err
}

func (h *testHost) PublicKeyCount(path string) (int, error) {
	out, err := h.runner.Run(context.Background(), "/usr/bin/ssh-keygen", "-l", "-f", path)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n, nil
}

func writeTestFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func testUID() int {
	u, err := user.Current()
	if err == nil {
		var uid int
		if _, err := fmt.Sscanf(u.Uid, "%d", &uid); err == nil {
			return uid
		}
	}
	return 0
}

// fakeHost is a tiny sshd -T stand-in for the successful path: it reads the
// managed file the operation just wrote, so a bad render cannot pass.
func fakeHost(name string, args []string) (string, error) {
	switch {
	case strings.HasSuffix(name, "ssh-keygen"):
		return "256 SHA256:test test@example (ED25519)\n", nil
	case strings.HasSuffix(name, "systemctl"):
		return "", nil
	case strings.HasSuffix(name, "sshd") && len(args) >= 1 && args[0] == "-t":
		return "syntax ok\n", nil
	case strings.HasSuffix(name, "sshd") && len(args) >= 1 && args[0] == "-T":
		return fakeEffective(args[len(args)-1]), nil
	}
	return "", fmt.Errorf("unexpected command %s %v", name, args)
}

func fakeEffective(main string) string {
	root := filepath.Dir(main)
	cfg, err := readConfig(root)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, port := range cfg.ports {
		fmt.Fprintf(&b, "port %d\n", port)
	}
	for _, key := range []string{"permitrootlogin", "passwordauthentication", "kbdinteractiveauthentication"} {
		if value := cfg.first[key]; value != "" {
			fmt.Fprintf(&b, "%s %s\n", key, value)
		}
	}
	return b.String()
}

func hardenRequest(port int) protocol.SSHHardenRequest {
	return protocol.SSHHardenRequest{
		Port: port, DisableRoot: true, DisablePassword: true, AdminUser: "deploy",
	}
}

func TestSSHDryRunPlansPortAndKeyWithoutWriting(t *testing.T) {
	f := newFixture(t)
	before, _ := os.ReadFile(f.main)
	req := hardenRequest(2222)
	req.DryRun = true
	got, err := f.mgr.Harden(context.Background(), req)
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !got.Available || !got.DryRun || got.Hostname != "test-host" {
		t.Fatalf("result = %+v", got)
	}
	if !samePorts(got.TargetPorts, []int{2222, 22}) || !samePorts(got.EscapePorts, []int{22}) {
		t.Fatalf("ports = target %v escape %v", got.TargetPorts, got.EscapePorts)
	}
	if !got.PublicKey.Valid || got.PublicKey.Keys != 1 {
		t.Fatalf("public key = %+v", got.PublicKey)
	}
	after, _ := os.ReadFile(f.main)
	if string(before) != string(after) {
		t.Fatal("dry-run modified sshd_config")
	}
	if _, err := os.Stat(filepath.Join(f.root, "saopanel", "99-hardening.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run created managed config: %v", err)
	}
}
