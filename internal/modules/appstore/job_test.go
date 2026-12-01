package appstore

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

func newJobModule(t *testing.T, running bool, job jobs.Job) (*Module, *memoryState, *bootRunner) {
	t.Helper()
	dir := t.TempDir()
	writeBootManifest(t, dir, "redis", false)
	st := newMemoryState()
	st.rec["redis"] = state.Record{ID: "redis", State: state.Running}
	runner := &bootRunner{
		running:   map[string]bool{"redis": running},
		startErr:  map[string]error{},
		reloadErr: map[string]error{},
	}
	m := New(Deps{
		Installer:   runner,
		State:       st,
		Jobs:        &fakeQueue{job: job},
		ManifestDir: dir,
		AppsRoot:    filepath.Join(dir, "apps"),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m, st, runner
}

// A failed app_start must leave the installed tree alone and mark the row
// stopped. Cleanup is for install/uninstall debris; calling it for a start
// failure deletes the very payload the next retry needs.
func TestFailedStartMarksStoppedAndDoesNotCleanPayload(t *testing.T) {
	m, st, runner := newJobModule(t, false, jobs.Job{
		ID: "j1", Kind: jobs.KindAppStart, Target: "redis",
		Status: jobs.StatusFailed, Message: "start_failed: process exited during startup",
	})

	out, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := out[0].State; got != string(state.Stopped) {
		t.Fatalf("view state = %q, want stopped", got)
	}
	if got := st.rec["redis"].State; got != state.Stopped {
		t.Fatalf("stored state = %q, want stopped", got)
	}
	if len(runner.cleaned) != 0 {
		t.Fatalf("start failure cleaned %v, want no payload cleanup", runner.cleaned)
	}
}

// A successful start job is not proof of a running process. If the process has
// already died, the card must say stopped rather than running.
func TestSuccessfulStartWithDeadProcessMarksStopped(t *testing.T) {
	m, st, _ := newJobModule(t, false, jobs.Job{
		ID: "j2", Kind: jobs.KindAppStart, Target: "redis",
		Status: jobs.StatusSucceeded,
	})

	out, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := out[0].State; got != string(state.Stopped) {
		t.Fatalf("view state = %q, want stopped", got)
	}
	if got := st.rec["redis"].State; got != state.Stopped {
		t.Fatalf("stored state = %q, want stopped", got)
	}
}

func TestSuccessfulStartWithLiveProcessStaysRunning(t *testing.T) {
	m, st, _ := newJobModule(t, true, jobs.Job{
		ID: "j3", Kind: jobs.KindAppStart, Target: "redis",
		Status: jobs.StatusSucceeded,
	})

	out, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := out[0].State; got != string(state.Running) {
		t.Fatalf("view state = %q, want running", got)
	}
	if got := st.rec["redis"].State; got != state.Running {
		t.Fatalf("stored state = %q, want running", got)
	}
}
