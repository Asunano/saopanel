package jobrepo_test

// ActiveForTarget is the per-target concurrency gate the domain endpoints use
// before they queue a second action for the same app (agent-api §9.3). It is a
// read over the same jobs rows every other method writes, so these tests run
// against the real node schema and the injected clock: "oldest wins" is only
// provable when created_at is exact.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
)

func activeOf(t *testing.T, r *jobrepo.Repo, kind, target string) (jobrepo.Job, bool) {
	t.Helper()
	job, found, err := r.ActiveForTarget(context.Background(), kind, target)
	if err != nil {
		t.Fatalf("ActiveForTarget(%q, %q): %v", kind, target, err)
	}
	return job, found
}

func TestActiveForTargetNone(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	if job, found := activeOf(t, r, "appstore.install", "nginx"); found {
		t.Fatalf("found %+v in an empty queue", job)
	}
}

// Both pre-terminal states hold the target: a request that reached the queue
// and one an executor is already running are equally in flight.
func TestActiveForTargetQueuedAndRunning(t *testing.T) {
	for _, status := range []jobrepo.Status{jobrepo.StatusQueued, jobrepo.StatusRunning} {
		t.Run(string(status), func(t *testing.T) {
			r, _, _ := newRepo(t, "n_test")
			created := mustCreate(t, r, jobrepo.Job{
				ID: "j_" + string(status), Kind: "appstore.install",
				Target: "nginx", Status: status,
			})
			job, found := activeOf(t, r, "appstore.install", "nginx")
			if !found {
				t.Fatalf("%s job is not active", status)
			}
			if job.ID != created.ID || job.Status != status {
				t.Fatalf("active = %+v, want %s job %s", job, status, created.ID)
			}
		})
	}
}

// A finished row is history. If it held the target, the app could never be
// upgraded again after its first install.
func TestActiveForTargetIgnoresTerminal(t *testing.T) {
	terminal := []jobrepo.Status{
		jobrepo.StatusSucceeded, jobrepo.StatusFailed,
		jobrepo.StatusCanceled, jobrepo.StatusTimeout, jobrepo.StatusInterrupted,
	}
	for _, status := range terminal {
		t.Run(string(status), func(t *testing.T) {
			r, _, _ := newRepo(t, "n_test")
			mustCreate(t, r, jobrepo.Job{
				ID: "j_done", Kind: "appstore.install",
				Target: "nginx", Status: status,
			})
			if job, found := activeOf(t, r, "appstore.install", "nginx"); found {
				t.Fatalf("%s row %+v still holds the target", status, job)
			}
		})
	}
}

// The gate is per kind and per target: an install of one app must not block a
// start of another, and an install must not block that same app's start (the
// kinds differ, so the design has the panel serialize what it wants to).
func TestActiveForTargetScopesKindAndTarget(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	mustCreate(t, r, jobrepo.Job{
		ID: "j_install", Kind: "appstore.install", Target: "nginx",
	})

	if job, found := activeOf(t, r, "appstore.install", "redis"); found {
		t.Fatalf("install of nginx answered for redis: %+v", job)
	}
	if job, found := activeOf(t, r, "appstore.start", "nginx"); found {
		t.Fatalf("install answered for start: %+v", job)
	}
	if _, found := activeOf(t, r, "appstore.install", "nginx"); !found {
		t.Fatal("the queued install is not active")
	}
}

// Oldest first: if two active rows ever exist for one target (a check-then-
// insert race the caller is supposed to prevent), the same job id is returned
// on every call instead of alternating.
func TestActiveForTargetOldestWins(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	first := mustCreate(t, r, jobrepo.Job{
		ID: "j_first", Kind: "appstore.install", Target: "nginx",
	})
	clk.Advance(time.Minute)
	mustCreate(t, r, jobrepo.Job{
		ID: "j_second", Kind: "appstore.install", Target: "nginx",
		Status: jobrepo.StatusRunning,
	})

	for i := 0; i < 2; i++ {
		job, found := activeOf(t, r, "appstore.install", "nginx")
		if !found || job.ID != first.ID {
			t.Fatalf("call %d = %+v (found %v), want oldest %s", i, job, found, first.ID)
		}
	}
}
