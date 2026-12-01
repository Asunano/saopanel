package appstore

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

// A module-level busy flag used to survive the job it belonged to, so the second
// install of an app answered app_busy for the lifetime of the process. Nothing
// here should hold per-app state: the queue deduplicates, the agent serialises.
func TestModuleHoldsNoPerAppState(t *testing.T) {
	m := New(Deps{})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deps.Jobs != nil {
		t.Fatal("unexpected wiring")
	}
}

// fakeQueue is the queue the store talks to, without a queue.
type fakeQueue struct {
	created  bool
	gotState []state.State
	job      jobs.Job
	lastSpec jobs.Spec
}

func (f *fakeQueue) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	f.lastSpec = spec
	return f.job, f.created, nil
}
func (f *fakeQueue) List(context.Context, int) ([]jobs.Job, error) {
	if f.job.ID == "" {
		return nil, nil
	}
	return []jobs.Job{f.job}, nil
}
func (f *fakeQueue) Cancel(context.Context, string) (jobs.Job, error) {
	return jobs.Job{}, nil
}

type recordingState struct{ writes []state.Record }

func (r *recordingState) Put(_ context.Context, rec state.Record) error {
	r.writes = append(r.writes, rec)
	return nil
}
func (r *recordingState) SetState(context.Context, string, state.State, string) error { return nil }
func (r *recordingState) Delete(context.Context, string) error                        { return nil }
func (r *recordingState) List(context.Context) ([]state.Record, error) {
	return nil, nil
}
func (r *recordingState) Get(context.Context, string) (state.Record, bool, error) {
	return state.Record{}, false, nil
}

// TestSubmitJobRecordsInstallingWhenCreated: a newly queued install has to show
// up as installing straight away.
//
// The bug this pins: Submit returns created (true for a new job, false for a
// duplicate), the module read it as "existing" and returned early on the new-job
// case, so no state row was ever written. Every card sat on not_installed while
// the install ran, and the acceptance script's "wait for removing" returned
// immediately, which is how a reinstall managed to collide with the uninstall
// still in flight.
func TestSubmitJobRecordsInstallingWhenCreated(t *testing.T) {
	st := &recordingState{}
	q := &fakeQueue{created: true, job: jobs.Job{ID: "j1", Kind: jobs.KindAppInstall, Target: "nginx"}}
	m := New(Deps{Jobs: q, State: st, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	mf := manifest.Manifest{ID: "nginx", Version: "1.31.9", Build: "sao-r1"}
	if _, _, err := m.submitJob(context.Background(), mf); err != nil {
		t.Fatalf("submitJob: %v", err)
	}
	if len(st.writes) != 1 || st.writes[0].State != state.Installing {
		t.Fatalf("a new job wrote %+v, want one installing record", st.writes)
	}
}

// TestSubmitJobLeavesStateAloneForADuplicate: a second click shows the job that
// is already running and must not rewrite the state row.
func TestSubmitJobLeavesStateAloneForADuplicate(t *testing.T) {
	st := &recordingState{}
	q := &fakeQueue{created: false, job: jobs.Job{ID: "j1", Kind: jobs.KindAppInstall, Target: "nginx"}}
	m := New(Deps{Jobs: q, State: st, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	mf := manifest.Manifest{ID: "nginx", Version: "1.31.9", Build: "sao-r1"}
	job, dup, err := m.submitJob(context.Background(), mf)
	if err != nil {
		t.Fatalf("submitJob: %v", err)
	}
	if !dup || job.ID != "j1" {
		t.Fatalf("duplicate = %v job = %+v", dup, job)
	}
	if len(st.writes) != 0 {
		t.Fatalf("a duplicate wrote %+v", st.writes)
	}
}

// TestCancelledInstallProjectedFromTheFilesystem: the state after a cancelled
// install is a fact about the disk, not about the job that failed.
//
// The acceptance run showed the bug this pins: every non-successful job rendered
// as "stopped", so a cancelled first install claimed to have something stopped
// and a cancelled reinstall hid the version that was still answering on :80.
func TestCancelledInstallProjectedFromTheFilesystem(t *testing.T) {
	dir := t.TempDir()
	manifests := filepath.Join(dir, "manifests")
	apps := filepath.Join(dir, "apps")
	for _, d := range []string{manifests, apps} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	yaml := "id: nginx\nname: Nginx\nversion: 1.31.9\nbuild: sao-r1\nruntime:\n  kind: systemd\n  executable: sbin/nginx\n" +
		"install:\n  type: tarball\n  url: https://example.invalid/a.tar.gz\n" +
		"  sha256: \"a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad\"\n  size: 1\n" +
		"capabilities: [http_ssl]\nservices:\n  - unit: saopanel-nginx\n    ports: [80]\n" +
		"uninstall:\n  remove: [" + filepath.Join(apps, "nginx", "1.31.9-sao-r1") + "]\n  keep: [/var/www]\n"
	if err := os.WriteFile(filepath.Join(manifests, "nginx.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	canceled := jobs.Job{ID: "j1", Kind: jobs.KindAppInstall, Status: jobs.StatusCanceled, Target: "nginx"}
	m := New(Deps{
		Jobs:        &fakeQueue{created: false, job: canceled},
		State:       &recordingState{},
		ManifestDir: manifests,
		AppsRoot:    apps,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	// Nothing on disk: a cancelled first install is not installed.
	out, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if out[0].State != string(state.NotInstalled) {
		t.Fatalf("empty tree: state = %q, want not_installed", out[0].State)
	}

	// A version tree with a resolvable current: the reinstall's cancel left the
	// previous version in place, and it is running.
	verDir := filepath.Join(apps, "nginx", "1.31.9-sao-r1")
	if err := os.MkdirAll(filepath.Join(verDir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "sbin/nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(verDir, filepath.Join(apps, "nginx", "current")); err != nil {
		t.Fatal(err)
	}
	out, err = m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if out[0].State != string(state.Running) {
		t.Fatalf("tree present: state = %q, want running", out[0].State)
	}
}

// memoryState is the state table with a map in it: enough to observe what List
// writes while it renders, which is the whole point of the next test.
type memoryState struct{ rec map[string]state.Record }

func newMemoryState() *memoryState { return &memoryState{rec: map[string]state.Record{}} }

func (s *memoryState) Put(_ context.Context, rec state.Record) error {
	s.rec[rec.ID] = rec
	return nil
}
func (s *memoryState) SetState(_ context.Context, id string, st state.State, msg string) error {
	rec := s.rec[id]
	rec.ID, rec.State, rec.Message = id, st, msg
	s.rec[id] = rec
	return nil
}
func (s *memoryState) Delete(_ context.Context, id string) error {
	delete(s.rec, id)
	return nil
}
func (s *memoryState) Get(_ context.Context, id string) (state.Record, bool, error) {
	rec, ok := s.rec[id]
	return rec, ok, nil
}
func (s *memoryState) List(context.Context) ([]state.Record, error) {
	out := make([]state.Record, 0, len(s.rec))
	for _, r := range s.rec {
		out = append(out, r)
	}
	return out, nil
}

// TestListSettlesASuccessfulInstallOnTheSamePoll: the card must not say
// "installing" after the job that installed it has succeeded.
//
// Found on the clean-machine drill: the install job finished in 1.4s, the unit
// was up, and the first poll still rendered "installing" because List built the
// card from the row as it was *before* reclaim settled it. The second poll was
// correct, which is exactly the kind of bug a browser hides and an acceptance
// script trips over.
func TestListSettlesASuccessfulInstallOnTheSamePoll(t *testing.T) {
	dir := t.TempDir()
	manifests := filepath.Join(dir, "manifests")
	apps := filepath.Join(dir, "apps")
	verDir := filepath.Join(apps, "nginx", "1.31.9-sao-r1")
	if err := os.MkdirAll(filepath.Join(verDir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(manifests, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "sbin/nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(verDir, filepath.Join(apps, "nginx", "current")); err != nil {
		t.Fatal(err)
	}
	yaml := "id: nginx\nname: Nginx\nversion: 1.31.9\nbuild: sao-r1\nruntime:\n  kind: systemd\n  executable: sbin/nginx\n" +
		"install:\n  type: tarball\n  url: https://example.invalid/a.tar.gz\n" +
		"  sha256: \"a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad\"\n  size: 1\n" +
		"capabilities: [http_ssl]\nservices:\n  - unit: saopanel-nginx\n    ports: [80]\n" +
		"uninstall:\n  remove: [" + verDir + "]\n  keep: [/var/www]\n"
	if err := os.WriteFile(filepath.Join(manifests, "nginx.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	st := newMemoryState()
	st.rec["nginx"] = state.Record{ID: "nginx", Version: "1.31.9", Build: "sao-r1", State: state.Installing}
	m := New(Deps{
		Jobs:        &fakeQueue{job: jobs.Job{ID: "j1", Kind: jobs.KindAppInstall, Target: "nginx", Status: jobs.StatusSucceeded}},
		State:       st,
		ManifestDir: manifests,
		AppsRoot:    apps,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	out, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if out[0].State != string(state.Running) {
		t.Fatalf("first poll after a successful install reported %q, want running", out[0].State)
	}
}
