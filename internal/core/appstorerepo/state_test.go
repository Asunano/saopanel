package appstorerepo_test

// The lifecycle writes that do not change the application version: a state
// transition (SetState) records what happened and a successful action (Bump)
// makes it observable. Neither is an upgrade, and the tests below pin the
// difference between the two counters the API projects from one row.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/appstorerepo"
)

// TestSetStateDoesNotBump: recording a transition is not a new version. A boot
// pass that re-reads what a dead run left behind must not make every cached
// ETag stale, so SetState moves only state/message/updated_at.
func TestSetStateDoesNotBump(t *testing.T) {
	ctx := context.Background()
	r, _, clk := newRepo(t, testNodeID)

	first := mustPut(t, r, sampleApp("nginx"))
	clk.Advance(time.Minute)

	got, err := r.SetState(ctx, "nginx", appstorerepo.Running, "active since boot")
	if err != nil {
		t.Fatalf("set state: %v", err)
	}
	if got.ResourceVersion != first.ResourceVersion {
		t.Errorf("resource version = %d, want unchanged %d",
			got.ResourceVersion, first.ResourceVersion)
	}
	if got.State != appstorerepo.Running || got.Message != "active since boot" {
		t.Errorf("state/message = %q/%q, want running/'active since boot'",
			got.State, got.Message)
	}
	if !got.UpdatedAt.After(first.UpdatedAt) {
		t.Errorf("updated_at = %v, want it after %v", got.UpdatedAt, first.UpdatedAt)
	}
	if got.Version != first.Version || got.VersionDir != first.VersionDir {
		t.Errorf("SetState changed the install fields: %+v", got)
	}
	if got.ETag() != first.ETag() {
		t.Errorf("ETag moved on SetState: %s -> %s", first.ETag(), got.ETag())
	}
}

// TestSetStateRejectsUnknownState keeps the closed set in one place; the state
// column has no CHECK constraint, so this package is the guard.
func TestSetStateRejectsUnknownState(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newRepo(t, testNodeID)
	mustPut(t, r, sampleApp("nginx"))

	if _, err := r.SetState(ctx, "nginx", "exploded", "?"); err == nil {
		t.Error("set state with an unknown value succeeded, want an error")
	}
	if _, err := r.SetState(ctx, "missing", appstorerepo.Running, ""); err != nil {
		wantErr(t, err, appstorerepo.ErrNotFound)
	}
}

// TestBumpMovesResourceVersion: the explicit half of a successful action that
// does not change the application version (start/stop/reload/uninstall).
func TestBumpMovesResourceVersion(t *testing.T) {
	ctx := context.Background()
	r, _, clk := newRepo(t, testNodeID)

	first := mustPut(t, r, sampleApp("nginx"))
	clk.Advance(time.Minute)

	got, err := r.Bump(ctx, "nginx")
	if err != nil {
		t.Fatalf("bump: %v", err)
	}
	if got.ResourceVersion != 2 {
		t.Errorf("resource version = %d, want 2", got.ResourceVersion)
	}
	if !got.UpdatedAt.After(first.UpdatedAt) {
		t.Errorf("updated_at = %v, want it after %v", got.UpdatedAt, first.UpdatedAt)
	}
	if got.Version != first.Version || got.State != first.State {
		t.Errorf("Bump changed the install fields: %+v", got)
	}
	if want := `"app:nginx:2"`; got.ETag() != want {
		t.Errorf("ETag = %s, want %s", got.ETag(), want)
	}
	if _, err := r.Bump(ctx, "missing"); err != nil {
		wantErr(t, err, appstorerepo.ErrNotFound)
	}
}
