package agentcore

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

// TestUnknownAppIsRefused: the panel sends an id; the agent decides from its own
// manifests. An id that is not there cannot be installed, whatever the panel
// believes.
func TestUnknownAppIsRefused(t *testing.T) {
	a := &Agent{log: slog.New(slog.NewTextHandler(io.Discard, nil)), appPaths: appPaths{ManifestDir: t.TempDir()}}
	for _, id := range []string{"nginx", "", "../etc", "ngin/x", "ngin x"} {
		if _, err := a.findApp(id); err == nil {
			t.Fatalf("%q was found in an empty manifest directory", id)
		}
	}
}

// TestUnknownKindIsRefused: a job kind the agent does not implement is a
// protocol mismatch, not something to guess at.
func TestUnknownKindIsRefused(t *testing.T) {
	for _, k := range []string{"", "app_upgrade", "shell", "backup"} {
		if err := validJobKind(k); err == nil {
			t.Fatalf("%q was accepted as a job kind", k)
		}
	}
	for _, k := range []string{"app_install", "app_uninstall"} {
		if err := validJobKind(k); err != nil {
			t.Fatalf("%q was rejected: %v", k, err)
		}
	}
}

// TestCancelUnknownJobIsHarmless: a cancel for a job that already ended must not
// panic or resurrect anything.
func TestCancelUnknownJobIsHarmless(t *testing.T) {
	r := newJobRegistry()
	if r.cancel("nope") {
		t.Fatal("cancel reported success for an unknown job")
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !r.add("j1", cancel) {
		t.Fatal("add refused the first registration")
	}
	if r.add("j1", cancel) {
		t.Fatal("add accepted the same job twice")
	}
	if !r.cancel("j1") {
		t.Fatal("cancel missed a registered job")
	}
	if ctx.Err() == nil {
		t.Fatal("cancel did not cancel the context")
	}
	r.done("j1")
}
