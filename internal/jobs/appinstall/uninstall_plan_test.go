package appinstall

// The uninstall plan: an uninstall that removes nothing used to report success,
// leaving the unit and the version tree in place.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/appstore/manifest"
)

// TestUninstallRejectsEmptyRemove: an empty list is a lie, not a no-op.
func TestUninstallRejectsEmptyRemove(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	app.Uninstall.Remove = nil
	err := h.inst.Uninstall(context.Background(), app, nil)
	if err == nil {
		t.Fatal("an empty remove list was accepted")
	}
	if code, _ := CodeOf(err); code != CodeManifest {
		t.Fatalf("code = %q, want %q", code, CodeManifest)
	}
	if len(h.env.calls) != 0 {
		t.Fatalf("an empty plan still touched systemd: %v", h.env.calls)
	}
}

// TestUninstallRejectsRelativeEscape: relative paths are resolved below the
// app root; a parent segment is still refused.
func TestUninstallRejectsRelativeEscape(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	app.Uninstall.Remove = []string{"../nginx/1.31.9-sao-r1"}
	err := h.inst.Uninstall(context.Background(), app, nil)
	if err == nil {
		t.Fatal("a relative escape was accepted")
	}
	if code, _ := CodeOf(err); code != CodeManifest {
		t.Fatalf("code = %q, want %q", code, CodeManifest)
	}
}

// TestUninstallRelativePathFollowsTheAppsRoot: a relative path is resolved
// under the installer's configured apps root, not under /var/lib/saopanel.
func TestUninstallRelativePathFollowsTheAppsRoot(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	tree := h.versionDir(app)
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	unitPath := h.inst.UnitPath(unitName(app))
	if err := os.WriteFile(unitPath, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Uninstall.Remove = []string{filepath.Base(tree), unitPath}
	if err := h.inst.Uninstall(context.Background(), app, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatal("relative remove did not delete the resolved version tree")
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatal("unit survived")
	}
}

// TestUninstallRejectsAPathOutsideTheApp: another app's tree, /etc/shadow and the
// panel's own unit are all out of bounds.
func TestUninstallRejectsAPathOutsideTheApp(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	for _, bad := range []string{
		"/etc/shadow",
		"/var/lib/saopanel/apps/php/8.3",
		"/etc/systemd/system/saopanel.service",
		"/etc/systemd/system/saopanel-nginx-evil.service",
	} {
		app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
		app.Uninstall.Remove = []string{bad}
		if err := h.inst.Uninstall(context.Background(), app, nil); err == nil {
			t.Fatalf("%q was accepted", bad)
		} else if code, _ := CodeOf(err); code != CodeManifest {
			t.Fatalf("%q: code = %q", bad, code)
		}
	}
}

// TestUninstallIncompleteWhenUnitStillPresent: the post-condition is what makes
// the job honest.
func TestUninstallIncompleteWhenUnitStillPresent(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	// Put the unit in place and make the "remove" list point at something that
	// will still exist afterwards: only the unit path is legitimate, so the test
	// keeps the unit and removes the tree by pointing remove at the tree twice.
	unitPath := h.inst.UnitPath(unitName(app))
	if err := os.WriteFile(unitPath, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := h.versionDir(app)
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	app.Uninstall.Remove = []string{tree}
	err := h.inst.Uninstall(context.Background(), app, nil)
	if err == nil {
		t.Fatal("uninstall reported success with the unit still present")
	}
	if code, _ := CodeOf(err); code != CodeUninstallIncomplete {
		t.Fatalf("code = %q, want %q", code, CodeUninstallIncomplete)
	}
}

// TestUninstallRemovesAndVerifies: the happy path still leaves nothing behind.
func TestUninstallRemovesAndVerifies(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	tree := h.versionDir(app)
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	unitPath := h.inst.UnitPath(unitName(app))
	if err := os.WriteFile(unitPath, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var steps []int
	err := h.inst.Uninstall(context.Background(), app, func(pct int, _ string) { steps = append(steps, pct) })
	if err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatal("unit survived")
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatal("version tree survived")
	}
	want := []int{20, 40, 40, 80, 100}
	if len(steps) != len(want) {
		t.Fatalf("progress = %v, want %v", steps, want)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("progress = %v, want %v", steps, want)
		}
	}
	_ = filepath.Join
	_ = manifest.Manifest{}
}

// TestInstallUninstallReinstallUnderCustomRoot is the --data drill at the
// installer boundary: the app root is a temporary directory, and the manifest
// follows it through {prefix} rather than naming /var/lib/saopanel.
func TestInstallUninstallReinstallUnderCustomRoot(t *testing.T) {
	art := tarball(t, "#!/bin/sh\n")
	url := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	app := appFor(h, art, url)

	keepDir := filepath.Join(h.root, "site-conf")
	keepFile := filepath.Join(keepDir, "keep.conf")
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepFile, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := h.inst.Install(context.Background(), app, nil); err != nil {
		t.Fatalf("first install: %v", err)
	}
	if err := h.inst.Uninstall(context.Background(), app, nil); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(h.versionDir(app)); !os.IsNotExist(err) {
		t.Fatal("version tree survived uninstall")
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("site-conf was removed: %v", err)
	}
	if err := h.inst.Install(context.Background(), app, nil); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.versionDir(app), "sbin/nginx")); err != nil {
		t.Fatalf("reinstall left no binary: %v", err)
	}
}
