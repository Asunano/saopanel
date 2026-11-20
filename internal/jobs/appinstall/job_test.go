package appinstall

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCleanupRemovesAHalfFinishedAttempt: a cancelled job dies by signal, so the
// only thing that can clear the directory is the parent. This is that clearing.
func TestCleanupRemovesAHalfFinishedAttempt(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	env := h.env
	inst := h.inst
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	dir := inst.VersionDir(app.ID, app.Dir())
	for _, p := range []string{filepath.Join(dir, "sbin"), dir + ".tmp", dir + ".tar.gz"} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
	}
	inst.Cleanup(context.Background(), app)
	for _, p := range []string{dir, dir + ".tmp", dir + ".tar.gz"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s survived cleanup", p)
		}
	}
	// reset-failed and daemon-reload must be attempted: a unit left in failed
	// state blocks the retry with "Unit is in failed state".
	var sawReset, sawReload bool
	for _, call := range env.calls {
		if strings.HasPrefix(call, "reset-failed") {
			sawReset = true
		}
		if strings.HasPrefix(call, "daemon-reload") {
			sawReload = true
		}
	}
	if !sawReset || !sawReload {
		t.Fatalf("cleanup did not reset the unit: reset=%v reload=%v", sawReset, sawReload)
	}
}

// TestFindManifestRejectsAnUnknownID: the child must not install something the
// package directory does not describe.
func TestFindManifestRejectsAnUnknownID(t *testing.T) {
	dir := t.TempDir()
	if _, err := findManifest(dir, "nginx"); err == nil {
		t.Fatal("an empty package directory produced a manifest")
	}
	writeManifest(t, dir, "nginx")
	m, err := findManifest(dir, "nginx")
	if err != nil {
		t.Fatalf("findManifest: %v", err)
	}
	if m.ID != "nginx" || unitOfManifest(m) != "saopanel-nginx" {
		t.Fatalf("manifest = %+v unit = %q", m, unitOfManifest(m))
	}
}

func writeManifest(t *testing.T, dir, id string) {
	t.Helper()
	body := `id: ` + id + `
name: Nginx
version: 1.31.9
build: sao-r1
runtime: systemd
install:
  type: tarball
  url: https://example.invalid/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1388470
capabilities: [http_ssl]
services:
  - unit: saopanel-nginx
    ports: [80]
uninstall:
  remove: ["/var/lib/saopanel/apps/nginx/1.31.9-sao-r1"]
  keep: ["/var/www"]
`
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}
