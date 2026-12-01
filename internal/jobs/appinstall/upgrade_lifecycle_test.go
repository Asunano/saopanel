package appinstall

// Upgrade lifecycle: an upgrade has to replace the process, not only current/.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
)

// orderedBackend records the lifecycle calls in the order the installer makes
// them, plus which tree current pointed at for every Start.
type orderedBackend struct {
	inst           *Installer
	calls          []string
	startTargets   []string
	failFirstStart bool
	starts         int
}

func (b *orderedBackend) Kind() string { return "recording" }

func (b *orderedBackend) Register(context.Context, manifest.Manifest) error {
	b.calls = append(b.calls, "register")
	return nil
}

func (b *orderedBackend) Unregister(context.Context, manifest.Manifest) error {
	b.calls = append(b.calls, "unregister")
	return nil
}

func (b *orderedBackend) Settle(context.Context, manifest.Manifest) error {
	b.calls = append(b.calls, "settle")
	return nil
}

func (b *orderedBackend) Start(_ context.Context, app manifest.Manifest) error {
	b.starts++
	target, _ := b.inst.currentTarget(app.ID)
	b.startTargets = append(b.startTargets, filepath.Base(target))
	b.calls = append(b.calls, "start")
	if b.failFirstStart && b.starts == 1 {
		return errors.New("new version did not start")
	}
	return nil
}

func (b *orderedBackend) Stop(context.Context, manifest.Manifest) error {
	b.calls = append(b.calls, "stop")
	return nil
}

func (b *orderedBackend) Reload(context.Context, manifest.Manifest) error { return nil }
func (b *orderedBackend) Running(context.Context, manifest.Manifest) (bool, error) {
	return false, nil
}

type cancelOnProbe struct {
	*fakeEnv
	cancel context.CancelFunc
	called bool
}

func (e *cancelOnProbe) Probe(context.Context, string) (int, error) {
	if e.called {
		return 200, nil
	}
	e.called = true
	e.cancel()
	return 500, nil
}

func requireSymlinks(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func serviceVersion(build string, ports []int) manifest.Manifest {
	return manifest.Manifest{
		ID: "mariadb", Name: "MariaDB", Version: "11.4.2", Build: build,
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/mariadb"},
		Install: manifest.Install{
			Type: "tarball",
			URL:  "https://example.invalid/mariadb-11.4.2-" + build + "-linux-amd64.tar.gz",
		},
		Services:  []manifest.Service{{Unit: "saopanel-mariadb", Ports: ports}},
		Uninstall: manifest.Uninstall{Remove: []string{manifest.PrefixPlaceholder}},
	}
}

func writeServiceVersion(t *testing.T, root string, m manifest.Manifest) string {
	t.Helper()
	dir := filepath.Join(root, m.ID, m.Dir())
	bin := filepath.Join(dir, m.Runtime.Executable)
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func currentPath(t *testing.T, inst *Installer, id string) string {
	t.Helper()
	target, err := os.Readlink(inst.Current(id))
	if err != nil {
		t.Fatalf("read current: %v", err)
	}
	return target
}

func assertCalls(t *testing.T, got []string, want string) {
	t.Helper()
	if joined := strings.Join(got, ","); joined != want {
		t.Fatalf("calls = %s, want %s", joined, want)
	}
}

func TestFreshInstallDoesNotStop(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend
	m := serviceVersion("sao-r1", nil)
	dir := writeServiceVersion(t, h.root, m)

	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	assertCalls(t, backend.calls, "register,start")
	if len(backend.startTargets) != 1 || backend.startTargets[0] != filepath.Base(dir) {
		t.Fatalf("start targets = %v, want the new tree", backend.startTargets)
	}
	if got := currentPath(t, h.inst, m.ID); got != dir {
		t.Fatalf("current = %s, want %s", got, dir)
	}
}

func TestCleanupFailedStopsBeforeUnregister(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend
	m := serviceVersion("sao-r2", nil)
	dir := writeServiceVersion(t, h.root, m)

	h.inst.cleanupFailed(context.Background(), m, dir)

	assertCalls(t, backend.calls, "stop,unregister")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("cleanupFailed left the failed tree behind")
	}
}

func TestUpgradeStopsBeforeStarting(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend

	old := serviceVersion("sao-r1", nil)
	oldDir := writeServiceVersion(t, h.root, old)
	if err := h.inst.pointCurrent(old.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	next := serviceVersion("sao-r2", nil)
	nextDir := writeServiceVersion(t, h.root, next)

	if err := h.inst.Install(context.Background(), next, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	assertCalls(t, backend.calls, "register,stop,start")
	if len(backend.startTargets) != 1 || backend.startTargets[0] != filepath.Base(nextDir) {
		t.Fatalf("start targets = %v, want the new tree", backend.startTargets)
	}
	if got := currentPath(t, h.inst, next.ID); got != nextDir {
		t.Fatalf("current = %s, want %s", got, nextDir)
	}
}

func TestStartFailureRestoresThePreviousProcess(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst, failFirstStart: true}
	h.inst.backend = backend

	old := serviceVersion("sao-r1", nil)
	oldDir := writeServiceVersion(t, h.root, old)
	if err := h.inst.pointCurrent(old.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	next := serviceVersion("sao-r2", nil)
	nextDir := writeServiceVersion(t, h.root, next)

	if err := h.inst.Install(context.Background(), next, nil); err == nil {
		t.Fatal("Install accepted a failed start")
	}
	assertCalls(t, backend.calls, "register,stop,start,stop,unregister,stop,register,settle,start")
	if len(backend.startTargets) != 2 ||
		backend.startTargets[0] != filepath.Base(nextDir) ||
		backend.startTargets[1] != filepath.Base(oldDir) {
		t.Fatalf("start targets = %v, want new then old", backend.startTargets)
	}
	if got := currentPath(t, h.inst, next.ID); got != oldDir {
		t.Fatalf("current = %s, want the old tree %s", got, oldDir)
	}
	if _, err := os.Stat(nextDir); !os.IsNotExist(err) {
		t.Fatal("the failed new tree was not removed")
	}
}

func TestProbeFailureRestoresThePreviousProcess(t *testing.T) {
	requireSymlinks(t)
	env := &fakeEnv{arch: "amd64"}
	h := newHarness(t, env)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.inst.env = &cancelOnProbe{fakeEnv: env, cancel: cancel}
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend

	old := serviceVersion("sao-r1", []int{18080})
	oldDir := writeServiceVersion(t, h.root, old)
	if err := h.inst.pointCurrent(old.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	next := serviceVersion("sao-r2", []int{18080})
	nextDir := writeServiceVersion(t, h.root, next)

	err := h.inst.Install(ctx, next, nil)
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != CodeProbe {
		t.Fatalf("err = %v, want probe failure", err)
	}
	assertCalls(t, backend.calls, "register,stop,start,stop,unregister,stop,register,settle,start")
	if len(backend.startTargets) != 2 ||
		backend.startTargets[0] != filepath.Base(nextDir) ||
		backend.startTargets[1] != filepath.Base(oldDir) {
		t.Fatalf("start targets = %v, want new then old", backend.startTargets)
	}
	if got := currentPath(t, h.inst, next.ID); got != oldDir {
		t.Fatalf("current = %s, want the old tree %s", got, oldDir)
	}
	if _, err := os.Stat(nextDir); !os.IsNotExist(err) {
		t.Fatal("the probe-failed new tree was not removed")
	}
}

func TestCancelledUpgradeRestoresThePreviousProcess(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend

	old := serviceVersion("sao-r1", nil)
	oldDir := writeServiceVersion(t, h.root, old)
	if err := h.inst.pointCurrent(old.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	next := serviceVersion("sao-r2", nil)
	nextDir := writeServiceVersion(t, h.root, next)
	if err := h.inst.rememberPrevious(next.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent(next.ID, nextDir); err != nil {
		t.Fatal(err)
	}

	h.inst.Cleanup(context.Background(), next)

	assertCalls(t, backend.calls, "stop,settle,start")
	if got := currentPath(t, h.inst, next.ID); got != oldDir {
		t.Fatalf("current = %s, want the old tree %s", got, oldDir)
	}
	if _, err := os.Stat(nextDir); !os.IsNotExist(err) {
		t.Fatal("the cancelled new tree was not removed")
	}
}

func TestFilesAppNeverStopsOrStarts(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend

	art := tarball(t, "ok")
	first := filesApp(art, filesURL)
	dir := filepath.Join(h.root, first.ID, first.Dir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.Install(context.Background(), first, nil); err != nil {
		t.Fatalf("files Install: %v", err)
	}

	next := filesApp(art, filesURL)
	next.Build = "sao-r2"
	nextDir := filepath.Join(h.root, next.ID, next.Dir())
	if err := os.MkdirAll(nextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.Install(context.Background(), next, nil); err != nil {
		t.Fatalf("files upgrade: %v", err)
	}
	if len(backend.calls) != 0 {
		t.Fatalf("a files app entered the service lifecycle: %v", backend.calls)
	}
	if got := currentPath(t, h.inst, next.ID); got != nextDir {
		t.Fatalf("current = %s, want %s", got, nextDir)
	}
}

func TestFilesCleanupNeverStopsOrStarts(t *testing.T) {
	requireSymlinks(t)
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	backend := &orderedBackend{inst: h.inst}
	h.inst.backend = backend

	art := tarball(t, "ok")
	old := filesApp(art, filesURL)
	oldDir := filepath.Join(h.root, old.ID, old.Dir())
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent(old.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	next := filesApp(art, filesURL)
	next.Build = "sao-r2"
	nextDir := filepath.Join(h.root, next.ID, next.Dir())
	if err := os.MkdirAll(nextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.rememberPrevious(next.ID, oldDir); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent(next.ID, nextDir); err != nil {
		t.Fatal(err)
	}

	h.inst.Cleanup(context.Background(), next)

	if len(backend.calls) != 0 {
		t.Fatalf("cleaning a files app entered the service lifecycle: %v", backend.calls)
	}
	if got := currentPath(t, h.inst, next.ID); got != oldDir {
		t.Fatalf("current = %s, want the old tree %s", got, oldDir)
	}
	if _, err := os.Stat(nextDir); !os.IsNotExist(err) {
		t.Fatal("the cancelled files tree was not removed")
	}
}
