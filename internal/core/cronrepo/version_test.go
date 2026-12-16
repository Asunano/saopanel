package cronrepo_test

// The conditional forms of the user edits: If-Match is a WHERE term, not a
// read-then-write check, so two clients that read the same version cannot both
// succeed.

import (
	"context"
	"errors"
	"sync"
	"testing"

	"saopanel/internal/core/cronrepo"
)

// TestP4CronUpdateWithVersionRejectsStale: the second writer of the same
// version is a typed conflict and the first writer's row survives.
func TestP4CronUpdateWithVersionRejectsStale(t *testing.T) {
	r, _, _ := newRepo(t)
	stale := mustCreate(t, r, sampleTask("cas"))

	stale.Name = "first"
	updated, err := r.UpdateWithVersion(context.Background(), stale, stale.ResourceVersion)
	if err != nil {
		t.Fatalf("first guarded update: %v", err)
	}
	if updated.ResourceVersion != 2 {
		t.Fatalf("resource_version = %d, want 2", updated.ResourceVersion)
	}

	stale.Name = "second"
	_, err = r.UpdateWithVersion(context.Background(), stale, stale.ResourceVersion)
	wantErr(t, err, cronrepo.ErrVersionConflict)
	if got := getTask(t, r, "cas"); got.Name != "first" || got.ResourceVersion != 2 {
		t.Errorf("stale update changed the row: name=%q rv=%d", got.Name, got.ResourceVersion)
	}
}

// TestP4CronConcurrentUpdateWithVersionOneConflict fires two writers that read
// the same version. Exactly one may win; the loser gets ErrVersionConflict.
func TestP4CronConcurrentUpdateWithVersionOneConflict(t *testing.T) {
	r, _, _ := newRepo(t)
	first := mustCreate(t, r, sampleTask("race"))
	second := first
	first.Name = "a"
	second.Name = "b"
	expected := first.ResourceVersion

	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = r.UpdateWithVersion(context.Background(), first, expected)
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = r.UpdateWithVersion(context.Background(), second, expected)
	}()
	wg.Wait()

	conflicts, wins := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case err != nil && errors.Is(err, cronrepo.ErrVersionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins/conflicts = %d/%d, want 1/1 (errors %v)", wins, conflicts, errs)
	}
	if got := getTask(t, r, "race"); got.ResourceVersion != 2 {
		t.Errorf("resource_version after the race = %d, want 2", got.ResourceVersion)
	}
}

// TestP4CronEnabledWithVersionRejectsStale: enabling is a versioned write too.
func TestP4CronEnabledWithVersionRejectsStale(t *testing.T) {
	r, _, _ := newRepo(t)
	created := mustCreate(t, r, sampleTask("toggle"))

	if _, err := r.EnabledWithVersion(context.Background(), "toggle", false, created.ResourceVersion); err != nil {
		t.Fatalf("first guarded toggle: %v", err)
	}
	_, err := r.EnabledWithVersion(context.Background(), "toggle", true, created.ResourceVersion)
	wantErr(t, err, cronrepo.ErrVersionConflict)
	if got := getTask(t, r, "toggle"); got.Enabled || got.ResourceVersion != 2 {
		t.Errorf("stale toggle changed the row: enabled=%v rv=%d", got.Enabled, got.ResourceVersion)
	}
}

// TestP4CronDeleteWithVersionRejectsStale: a stale DELETE must not remove a row
// somebody else just edited.
func TestP4CronDeleteWithVersionRejectsStale(t *testing.T) {
	r, db, _ := newRepo(t)
	created := mustCreate(t, r, sampleTask("del"))

	updated, err := r.Enabled(context.Background(), "del", false)
	if err != nil {
		t.Fatalf("toggle: %v", err)
	}
	err = r.DeleteWithVersion(context.Background(), "del", created.ResourceVersion)
	wantErr(t, err, cronrepo.ErrVersionConflict)
	if n := countTasks(t, db); n != 1 {
		t.Fatalf("rows after stale delete = %d, want 1", n)
	}

	if err := r.DeleteWithVersion(context.Background(), "del", updated.ResourceVersion); err != nil {
		t.Fatalf("fresh guarded delete: %v", err)
	}
	if n := countTasks(t, db); n != 0 {
		t.Errorf("rows after guarded delete = %d, want 0", n)
	}
}

// TestP4CronGuardedWritesUnknownAreNotFound: a guarded write on a task that is
// gone is 404, not 409 — the distinction the API needs for a client that is out
// of date in two different ways.
func TestP4CronGuardedWritesUnknownAreNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	task := sampleTask("ghost")

	_, err := r.UpdateWithVersion(ctx, task, 1)
	wantErr(t, err, cronrepo.ErrNotFound)
	_, err = r.EnabledWithVersion(ctx, "ghost", true, 1)
	wantErr(t, err, cronrepo.ErrNotFound)
	wantErr(t, r.DeleteWithVersion(ctx, "ghost", 1), cronrepo.ErrNotFound)
}
