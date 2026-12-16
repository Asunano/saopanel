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
