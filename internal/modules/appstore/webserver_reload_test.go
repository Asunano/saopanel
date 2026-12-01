package appstore

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

// writeReloadManifest writes the two shapes this slice needs: a files app and
// a service that advertises a capability.
func writeReloadManifest(t *testing.T, dir, id string, files bool, caps ...string) {
	t.Helper()
	body := "id: " + id + "\nname: " + id + "\nversion: 1.0.0\nbuild: sao-r1\n"
	if files {
		body += "kind: files\nports: [8081]\n"
	} else {
		body += "runtime:\n  kind: systemd\n  executable: sbin/" + id + "\n" +
			"services:\n  - unit: saopanel-" + id + "\n    ports: [80]\n"
	}
	if len(caps) > 0 {
		body += "capabilities: [" + strings.Join(caps, ", ") + "]\n"
	}
	body += "install:\n  type: tarball\n" +
		"  url: https://example.invalid/" + id + "-1.0.0-sao-r1-linux-amd64.tar.gz\n" +
		"  sha256: \"" + bootSHA + "\"\n  size: 1\n" +
		"uninstall:\n  remove:\n    - \"{prefix}\"\n"
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFilesChangeModule(t *testing.T, job jobs.Job, phpState state.State, nginx *state.State) (*Module, *memoryState, *bootRunner) {
	t.Helper()
	root := t.TempDir()
	manifests := filepath.Join(root, "manifests")
	if err := os.MkdirAll(manifests, 0o755); err != nil {
		t.Fatal(err)
	}
	writeReloadManifest(t, manifests, "phpmyadmin", true, "phpmyadmin")
	if nginx != nil {
		writeReloadManifest(t, manifests, "nginx", false, webServerCapability)
	}

	st := newMemoryState()
	st.rec["phpmyadmin"] = state.Record{
		ID: "phpmyadmin", State: phpState, Capabilities: []string{"phpmyadmin"},
	}
	if nginx != nil {
		st.rec["nginx"] = state.Record{
			ID: "nginx", State: *nginx, Capabilities: []string{webServerCapability},
		}
	}
	runner := &bootRunner{
		running: map[string]bool{}, startErr: map[string]error{}, reloadErr: map[string]error{},
	}
	m := New(Deps{
		Installer:   runner,
		State:       st,
		Jobs:        &fakeQueue{job: job},
		ManifestDir: manifests,
		AppsRoot:    filepath.Join(root, "apps"),
		UnitDir:     filepath.Join(root, "units"),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m, st, runner
}

func filesJob(id string, kind jobs.Kind) jobs.Job {
	return jobs.Job{ID: id, Kind: kind, Target: "phpmyadmin", Status: jobs.StatusSucceeded}
}

func TestFilesInstallReloadsWebServerOnce(t *testing.T) {
	running := state.Running
	m, st, runner := newFilesChangeModule(t, filesJob("j-install-files", jobs.KindAppInstall), state.Installing, &running)

	for i := 0; i < 2; i++ {
		if _, err := m.List(context.Background()); err != nil {
			t.Fatalf("List: %v", err)
		}
	}
	if len(runner.reloaded) != 1 || runner.reloaded[0] != "nginx" {
		t.Fatalf("reloaded = %v, want nginx exactly once", runner.reloaded)
	}
	if got := st.rec["phpmyadmin"].State; got != state.Running {
		t.Fatalf("phpmyadmin state = %q, want running", got)
	}
}

func TestFilesUninstallReloadsWebServer(t *testing.T) {
	running := state.Running
	m, st, runner := newFilesChangeModule(t, filesJob("j-uninstall-files", jobs.KindAppUninstall), state.Running, &running)

	if _, err := m.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runner.reloaded) != 1 || runner.reloaded[0] != "nginx" {
		t.Fatalf("reloaded = %v, want nginx once", runner.reloaded)
	}
	if _, ok := st.rec["phpmyadmin"]; ok {
		t.Fatal("a completed uninstall left its state row behind")
	}
}

func TestFilesReloadWithoutWebServerIsHarmless(t *testing.T) {
	m, st, runner := newFilesChangeModule(t, filesJob("j-no-web", jobs.KindAppInstall), state.Installing, nil)

	if _, err := m.List(context.Background()); err != nil {
		t.Fatalf("List without a web server: %v", err)
	}
	if len(runner.reloaded) != 0 {
		t.Fatalf("reloaded without a web server: %v", runner.reloaded)
	}
	if got := st.rec["phpmyadmin"].State; got != state.Running {
		t.Fatalf("phpmyadmin state = %q, want running", got)
	}
}

func TestFilesReloadSkipsAStoppedWebServer(t *testing.T) {
	stopped := state.Stopped
	m, _, runner := newFilesChangeModule(t, filesJob("j-web-stopped", jobs.KindAppInstall), state.Installing, &stopped)

	if _, err := m.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runner.reloaded) != 0 {
		t.Fatalf("reloaded a stopped web server: %v", runner.reloaded)
	}
}

func TestFilesReloadFailureDoesNotChangeInstallResult(t *testing.T) {
	running := state.Running
	m, st, runner := newFilesChangeModule(t, filesJob("j-reload-failed", jobs.KindAppInstall), state.Installing, &running)
	runner.reloadErr["nginx"] = errors.New("nginx refused the reload")

	if _, err := m.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runner.reloaded) != 1 {
		t.Fatalf("reload attempts = %v, want one", runner.reloaded)
	}
	if got := st.rec["phpmyadmin"].State; got != state.Running {
		t.Fatalf("phpmyadmin state = %q, want running after a failed reload", got)
	}
}

func TestHasVersionUsesTheManifestExecutable(t *testing.T) {
	apps := t.TempDir()
	mf := manifest.Manifest{
		ID: "php-fpm", Version: "8.3.5", Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/php-fpm"},
	}
	dir := filepath.Join(apps, mf.ID, mf.Dir())
	if err := os.MkdirAll(filepath.Join(dir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sbin", "nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{AppsRoot: apps, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if m.hasVersion(mf) {
		t.Fatal("hasVersion counted an nginx binary for a php-fpm app")
	}
	if err := os.WriteFile(filepath.Join(dir, "sbin", "php-fpm"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !m.hasVersion(mf) {
		t.Fatal("hasVersion did not find the manifest executable")
	}
}

func TestServingUsesTheManifestExecutable(t *testing.T) {
	apps := t.TempDir()
	mf := manifest.Manifest{
		ID: "php-fpm", Version: "8.3.5", Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/php-fpm"},
	}
	dir := filepath.Join(apps, mf.ID, mf.Dir())
	if err := os.MkdirAll(filepath.Join(dir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sbin", "php-fpm"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, dir, filepath.Join(apps, mf.ID, "current"))
	m := New(Deps{AppsRoot: apps, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if !m.serving(mf) {
		t.Fatal("serving did not resolve the manifest executable through current")
	}
}

func TestFilesPayloadUsesCurrentDirectory(t *testing.T) {
	apps := t.TempDir()
	mf := manifest.Manifest{ID: "phpmyadmin", Version: "5.2.2", Build: "sao-r1", Kind: manifest.KindFiles}
	dir := filepath.Join(apps, mf.ID, mf.Dir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, dir, filepath.Join(apps, mf.ID, "current"))
	m := New(Deps{AppsRoot: apps, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if !m.hasVersion(mf) || !m.serving(mf) {
		t.Fatal("files app current directory was not treated as installed payload")
	}
}

func TestFilesVersionDirectoryWithoutCurrentIsNotInstalled(t *testing.T) {
	apps := t.TempDir()
	mf := manifest.Manifest{ID: "phpmyadmin", Version: "5.2.2", Build: "sao-r1", Kind: manifest.KindFiles}
	if err := os.MkdirAll(filepath.Join(apps, mf.ID, mf.Dir()), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{AppsRoot: apps, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if m.hasVersion(mf) {
		t.Fatal("a files version directory without current was treated as installed")
	}
}

func symlinkOrSkip(t *testing.T, oldname, newname string) {
	t.Helper()
	if err := os.Symlink(oldname, newname); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}
