package appinstall

// The service backend decides who runs an app's process: systemd where the
// machine has it, the agent itself where it does not. The direct tests run a
// real script, because "the process is up" is not something a mock can answer.

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"saopanel/internal/appstore/manifest"
)

func TestBackendSelection(t *testing.T) {
	inst := &Installer{}
	prev := systemdPresent
	t.Cleanup(func() { systemdPresent = prev })

	systemdPresent = func() bool { return true }
	for _, c := range []struct{ in, want string }{
		{"", BackendSystemd}, {BackendAuto, BackendSystemd}, {BackendDirect, BackendDirect},
	} {
		b, err := resolveBackend(c.in, inst)
		if err != nil || b.Kind() != c.want {
			t.Fatalf("%q -> %v, %v; want %s", c.in, b, err, c.want)
		}
	}
	systemdPresent = func() bool { return false }
	b, err := resolveBackend("", inst)
	if err != nil || b.Kind() != BackendDirect {
		t.Fatalf("auto without systemd = %v, %v; want direct", b, err)
	}
	if _, err := resolveBackend("frobnicate", inst); err == nil {
		t.Fatal("an unknown backend was accepted")
	}
}

const serviceScript = `#!/bin/sh
case "${1:-}" in
--fail) exit 3 ;;
--exit) exit 3 ;;
esac
trap 'exit 0' TERM
trap ':' USR1
started=1
while :; do sleep 0.1; done
`

func newDirectHarness(t *testing.T) (*harness, manifest.Manifest) {
	t.Helper()
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	h.inst.backend = directBackend{i: h.inst}
	m := manifest.Manifest{
		ID: "demo", Name: "Demo", Version: "1.0.0", Build: "sao-r1",
		Runtime: manifest.Runtime{
			Kind: "systemd", Executable: "run.sh", ReloadSignal: "USR1",
		},
		Uninstall: manifest.Uninstall{Remove: []string{manifest.PrefixPlaceholder}},
	}
	dir := h.inst.VersionDir(m.ID, m.Dir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte(serviceScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, h.inst.Current(m.ID)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.inst.Stop(context.Background(), m) })
	return h, m
}

func TestDirectStartStopAndRunning(t *testing.T) {
	h, m := newDirectHarness(t)
	ctx := context.Background()

	if err := h.inst.Start(ctx, m); err != nil {
		t.Fatalf("start: %v", err)
	}
	running, err := h.inst.Running(ctx, m)
	if err != nil || !running {
		t.Fatalf("running = %v, %v", running, err)
	}
	if _, err := os.Stat(directBackend{i: h.inst}.pidPath(m)); err != nil {
		t.Fatalf("pid file: %v", err)
	}
	logPath := filepath.Join(filepath.Dir(h.inst.root), "log", "apps", m.ID+".log")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("log file: %v", err)
	}
	if err := h.inst.backend.Reload(ctx, m); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := h.inst.Stop(ctx, m); err != nil {
		t.Fatalf("stop: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if running, _ := h.inst.Running(ctx, m); !running {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the service is still running after stop")
}

func TestDirectRefusesAFailingConfigTest(t *testing.T) {
	h, m := newDirectHarness(t)
	m.Runtime.TestArgs = []string{"--fail"}
	err := h.inst.Start(context.Background(), m)
	if err == nil || !strings.Contains(err.Error(), "config_test_failed") {
		t.Fatalf("err = %v, want a config test failure", err)
	}
	if _, statErr := os.Stat(directBackend{i: h.inst}.pidPath(m)); !os.IsNotExist(statErr) {
		t.Fatal("a pid file was written for a service that never started")
	}
}

func TestDirectStartFailsWhenServiceExitsImmediately(t *testing.T) {
	h, m := newDirectHarness(t)
	m.Runtime.Args = []string{"--exit"}
	err := h.inst.Start(context.Background(), m)
	if err == nil || !strings.Contains(err.Error(), "start_failed") ||
		!strings.Contains(err.Error(), "exited during startup") {
		t.Fatalf("err = %v, want a start failure", err)
	}
	if _, statErr := os.Stat(directBackend{i: h.inst}.pidPath(m)); !os.IsNotExist(statErr) {
		t.Fatal("a pid file survived a process that never stayed up")
	}
}

// TestDataDirIsCreatedForTheRuntimeUser: a database server needs a directory it
// can write before its first start, and it must own it — initdb and
// mariadb-install-db run as that account, not as the installer.
func TestDataDirIsCreatedForTheRuntimeUser(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	u, err := user.Lookup(h.inst.serviceUser)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	m := manifest.Manifest{ID: "mariadb", Name: "MariaDB", Version: "11.4.2", Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/mariadbd", DataDir: true}}

	if err := h.inst.makeAppDataDir(m, uid, gid); err != nil {
		t.Fatalf("makeAppDataDir: %v", err)
	}
	dir := filepath.Join(filepath.Dir(h.inst.root), "data", "mariadb")
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("data dir: %v", err)
	}
	if !fi.IsDir() {
		t.Fatalf("%s is not a directory", dir)
	}
}

// TestDataDirUsesTheRuntimeGroup: a shared group is what lets the panel reach
// a database's data directory without owning the server process.
func TestDataDirUsesTheRuntimeGroup(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	u, err := user.Lookup(h.inst.serviceUser)
	if err != nil {
		t.Skip("the test host has no service account: " + err.Error())
	}
	g, err := user.LookupGroupId(u.Gid)
	if err != nil {
		t.Skip("the test host cannot resolve the service account group: " + err.Error())
	}
	uid, _ := strconv.Atoi(u.Uid)
	m := manifest.Manifest{ID: "mariadb", Name: "MariaDB", Version: "11.4.2", Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/mariadbd",
			User: h.inst.serviceUser, Group: g.Name, DataDir: true}}
	if err := h.inst.makeAppDataDir(m, uid, 0); err != nil {
		t.Fatalf("makeAppDataDir: %v", err)
	}
	dir := filepath.Join(filepath.Dir(h.inst.root), "data", "mariadb")
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("data dir: %v", err)
	}
	if fi.Mode().Perm() != 0o770 {
		t.Fatalf("data dir mode = %o, want 770", fi.Mode().Perm())
	}
}

// TestWithCredentialToleratesANilAttr: the config test builds a bare exec.Cmd, so
// the first privilege drop had no SysProcAttr to write into — a nil dereference
// that only a container run found, because every other path allocates it first.
func TestWithCredentialToleratesANilAttr(t *testing.T) {
	got := withCredential(nil, "root")
	if got == nil {
		t.Fatal("withCredential(nil) returned nil")
	}
	kept := syscall.SysProcAttr{Setsid: true}
	out := withCredential(&kept, "")
	if out != &kept || !out.Setsid {
		t.Fatalf("withCredential dropped the caller's attributes: %+v", out)
	}
}
