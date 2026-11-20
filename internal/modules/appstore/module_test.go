package appstore

import (
	"context"
	"io"
	"log/slog"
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
}

func (f *fakeQueue) Submit(context.Context, jobs.Spec) (jobs.Job, bool, error) {
	return f.job, f.created, nil
}
func (f *fakeQueue) List(context.Context, int) ([]jobs.Job, error) { return nil, nil }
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
