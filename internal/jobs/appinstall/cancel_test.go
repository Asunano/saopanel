package appinstall

// Cancelling an install: a first install has to leave nothing behind, a reinstall
// has to put the previous version back and start it.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cancelledAttempt puts the tree where activate() would have left it: the new
// version unpacked, current already pointing at it, and the record of what was
// there before.
func cancelledAttempt(t *testing.T, h *harness, previous string) {
	t.Helper()
	if err := os.MkdirAll(h.versionDir(appAt(h, "1.31.9")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.rememberPrevious("nginx", previous); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent("nginx", h.versionDir(appAt(h, "1.31.9"))); err != nil {
		t.Fatal(err)
	}
}

// TestCancelFreshInstallLeavesNoDanglingCurrent: nothing was installed, so after
// the cancel nothing may look installed - not the directory, not current, not the
// unit.
func TestCancelFreshInstallLeavesNoDanglingCurrent(t *testing.T) {
	env := &fakeEnv{arch: "amd64"}
	h := newHarness(t, env)
	m := appAt(h, "1.31.9")
	cancelledAttempt(t, h, "")

	// The unit exists because activate() writes it before starting.
	if err := os.WriteFile(h.inst.UnitPath(unitName(m)), []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h.inst.Cleanup(context.Background(), m)

	if _, err := os.Stat(h.versionDir(m)); !os.IsNotExist(err) {
		t.Fatal("the cancelled version tree survived")
	}
	if _, err := os.Lstat(h.inst.Current("nginx")); !os.IsNotExist(err) {
		t.Fatal("current survived a cancelled first install: it points at a tree that is gone")
	}
	if _, err := os.Stat(h.inst.UnitPath(unitName(m))); !os.IsNotExist(err) {
		t.Fatal("the unit survived a cancelled first install")
	}
	if err := h.inst.verifyCurrent(m); err != nil {
		t.Fatalf("verifyCurrent after a fresh cancel: %v", err)
	}
	joined := strings.Join(env.calls, " ")
	// Stop, not disable: the unit file is deleted two lines later, so the only
	// thing that matters is that the process is not left running.
	if !strings.Contains(joined, "stop saopanel-nginx") {
		t.Fatalf("the unit was never stopped: a removed unit file does not stop its process: %v", env.calls)
	}
	if !strings.Contains(joined, "reset-failed") {
		t.Fatalf("reset-failed was not called: %v", env.calls)
	}
	if !strings.Contains(strings.Join(env.calls, " "), "daemon-reload") {
		t.Fatalf("daemon-reload was not called: %v", env.calls)
	}
}

// TestCancelReinstallRestoresPreviousCurrentAndStarts: the version that was
// running before the attempt is the version that runs after it.
func TestCancelReinstallRestoresPreviousCurrentAndStarts(t *testing.T) {
	env := &fakeEnv{arch: "amd64", probe: 200}
	h := newHarness(t, env)
	m := appAt(h, "1.31.9")

	// A previous version, complete enough to be runnable.
	prev := h.versionDir(m)
	if err := os.MkdirAll(filepath.Join(prev, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prev, "sbin/nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent("nginx", prev); err != nil {
		t.Fatal(err)
	}

	// The new attempt: a different version directory, current already moved.
	next := appAt(h, "1.32.0")
	if err := os.MkdirAll(h.versionDir(next), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.rememberPrevious("nginx", prev); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.pointCurrent("nginx", h.versionDir(next)); err != nil {
		t.Fatal(err)
	}

	h.inst.Cleanup(context.Background(), next)

	got, err := os.Readlink(h.inst.Current("nginx"))
	if err != nil {
		t.Fatalf("current is gone after a cancelled reinstall: %v", err)
	}
	if got != prev {
		t.Fatalf("current -> %s, want %s", got, prev)
	}
	if _, err := os.Stat(h.versionDir(next)); !os.IsNotExist(err) {
		t.Fatal("the cancelled attempt's tree survived")
	}
	joined := strings.Join(env.calls, " ")
	for _, want := range []string{"reset-failed", "enable --now", "daemon-reload"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("%q was not called: %v", want, env.calls)
		}
	}
	if err := h.inst.verifyCurrent(next); err != nil {
		t.Fatalf("verifyCurrent after a reinstall cancel: %v", err)
	}
}
