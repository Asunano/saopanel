package appinstall

// The guard that stops an old attempt from touching a newer version's unit.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUninstallOfAnOldVersionDoesNotStopTheNewUnit: a job carries the app, and
// the app's current version can move between submit and run. Stopping then
// would kill the unit the newer install just started.
func TestUninstallOfAnOldVersionDoesNotStopTheNewUnit(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	dir := h.versionDir(app)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// current points at a newer version than the one this job is about.
	newer := filepath.Join(h.root, app.ID, "1.32.0-sao-r1")
	if err := os.MkdirAll(newer, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(newer, h.inst.Current(app.ID)); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.Uninstall(context.Background(), app, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, call := range h.env.calls {
		if strings.HasPrefix(call, "stop ") || strings.HasPrefix(call, "disable ") {
			t.Fatalf("an old attempt stopped the unit: %v", h.env.calls)
		}
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("the guard also skipped removing the old tree")
	}
}
