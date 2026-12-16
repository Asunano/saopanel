package appstorerepo_test

// Behaviour of sp_appstore_installed through appstorerepo: the resource-version
// rules, the ownership stamp, and the read/write paths the appstore service
// composes. The one rule every test here is about: Version (the application
// version, API app_version) and ResourceVersion (the concurrency version, the
// ETag number) are separate counters and never substitute for each other.

import (
	"context"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/appstorerepo"
)

// TestPutInsertsAtResourceVersionOne: a fresh install starts the concurrency
// counter at 1 regardless of what the caller put in ResourceVersion, stores the
// row it was given, and stamps node_id and updated_at itself.
func TestPutInsertsAtResourceVersionOne(t *testing.T) {
	ctx := context.Background()
	r, db, clk := newRepo(t, testNodeID)

	want := sampleApp("nginx")
	want.ResourceVersion = 41 // caller's value: ignored, the repo owns the counter
	got, err := r.Put(ctx, want)
	if err != nil {
		t.Fatalf("put app: %v", err)
	}

	want.ResourceVersion = 1
	want.UpdatedAt = clk.Now()
	assertSameRow(t, want, got)
	if got.Bump {
		t.Error("returned record has Bump set, want the request flag cleared")
	}
	if want := `"app:nginx:1"`; got.ETag() != want {
		t.Errorf("ETag = %s, want %s", got.ETag(), want)
	}
	if n := countApps(t, db); n != 1 {
		t.Errorf("row count = %d, want 1", n)
	}
	assertDBNodeID(t, db, "nginx", testNodeID)

	stored, err := r.Get(ctx, "nginx")
	if err != nil {
		t.Fatalf("get app: %v", err)
	}
	assertSameRow(t, got, stored)
}

// TestPutStoresEmptyCapabilitiesAsArray keeps caps_json a JSON array: the column
// is NOT NULL DEFAULT '[]', and "no capabilities" is an empty array, not NULL
// and not the empty string.
func TestPutStoresEmptyCapabilitiesAsArray(t *testing.T) {
	ctx := context.Background()
	r, db, _ := newRepo(t, testNodeID)

	rec := sampleApp("static")
	rec.Capabilities = nil
	got := mustPut(t, r, rec)
	if got.Capabilities == nil {
		t.Error("Capabilities is nil, want an empty slice")
	}
	if len(got.Capabilities) != 0 {
		t.Errorf("Capabilities = %v, want empty", got.Capabilities)
	}
	var raw string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT caps_json FROM sp_appstore_installed WHERE id = 'static'`).Scan(&raw); err != nil {
		t.Fatalf("read caps_json: %v", err)
	}
	if raw != "[]" {
		t.Errorf("caps_json = %q, want []", raw)
	}
}

// TestPutForcesNodeID: the repository stamps its own id, on insert and on
// update. Record has no NodeID field, so this is the only way ownership could
// be wrong — and it must not be.
func TestPutForcesNodeID(t *testing.T) {
	ctx := context.Background()
	r, db, clk := newRepo(t, testNodeID)

	mustPut(t, r, sampleApp("nginx"))
	assertDBNodeID(t, db, "nginx", testNodeID)

	// A second repository on the same database (a different agent id, as in a
	// copied state directory) rewrites the ownership column on its Put.
	other := appstorerepo.New(db.SQL(), "n_other", clk.Now)
	if _, err := other.Put(ctx, sampleApp("nginx")); err != nil {
		t.Fatalf("put with other node id: %v", err)
	}
	assertDBNodeID(t, db, "nginx", "n_other")
	if n := countApps(t, db); n != 1 {
		t.Errorf("row count = %d, want 1", n)
	}
}

// TestPutDuplicateIDUpdatesSameRow: putting an id that exists is an upsert, not
// a second row and not a constraint error. The same application version leaves
// resource_version alone — an idempotent retry must not invalidate the ETag a
// client holds — while the rest of the row follows the caller.
func TestPutDuplicateIDUpdatesSameRow(t *testing.T) {
	ctx := context.Background()
	r, db, clk := newRepo(t, testNodeID)

	first := mustPut(t, r, sampleApp("nginx"))
	clk.Advance(time.Minute)

	second := sampleApp("nginx")
	second.State = appstorerepo.Running
	second.Message = ""
	got, err := r.Put(ctx, second)
	if err != nil {
		t.Fatalf("re-put same version: %v", err)
	}
	if got.ResourceVersion != 1 {
		t.Errorf("resource version = %d, want 1 (same app version does not bump)",
			got.ResourceVersion)
	}
	if got.State != appstorerepo.Running || got.Message != "" {
		t.Errorf("state/message = %q/%q, want running/''", got.State, got.Message)
	}
	if !got.UpdatedAt.After(first.UpdatedAt) {
		t.Errorf("updated_at = %v, want it after %v", got.UpdatedAt, first.UpdatedAt)
	}
	if n := countApps(t, db); n != 1 {
		t.Errorf("row count = %d, want 1 (upsert, not insert)", n)
	}
	if got.ETag() != first.ETag() {
		t.Errorf("ETag moved on a same-version write: %s -> %s", first.ETag(), got.ETag())
	}
}

// TestPutBumpsOnVersionChange: an upgrade is a new application version, so the
// concurrency counter moves by exactly one and the ETag changes.
func TestPutBumpsOnVersionChange(t *testing.T) {
	ctx := context.Background()
	r, db, clk := newRepo(t, testNodeID)

	first := mustPut(t, r, sampleApp("nginx"))
	clk.Advance(time.Minute)

	upgrade := sampleApp("nginx")
	upgrade.Version = "1.28.0"
	upgrade.Build = "2"
	upgrade.VersionDir = "/opt/apps/nginx/1.28.0"
	upgrade.State = appstorerepo.Running
	got, err := r.Put(ctx, upgrade)
	if err != nil {
		t.Fatalf("put upgrade: %v", err)
	}

	if got.ResourceVersion != 2 {
		t.Errorf("resource version = %d, want 2 after a version change", got.ResourceVersion)
	}
	if got.Version != "1.28.0" || got.Build != "2" || got.VersionDir != "/opt/apps/nginx/1.28.0" {
		t.Errorf("version/build/dir = %q/%q/%q, want the upgrade values",
			got.Version, got.Build, got.VersionDir)
	}
	if got.ETag() == first.ETag() {
		t.Errorf("ETag unchanged after upgrade: %s", got.ETag())
	}
	if n := countApps(t, db); n != 1 {
		t.Errorf("row count = %d, want 1", n)
	}
}

// TestPutExplicitBumpIsOneShot: Record.Bump makes one write observable without
// an application-version change (a reinstall of the same version). It is a
// request, not a stored column: the next ordinary Put does not keep bumping.
func TestPutExplicitBumpIsOneShot(t *testing.T) {
	r, _, clk := newRepo(t, testNodeID)

	mustPut(t, r, sampleApp("nginx"))
	clk.Advance(time.Minute)

	again := sampleApp("nginx")
	again.Bump = true
	got := mustPut(t, r, again)
	if got.ResourceVersion != 2 {
		t.Errorf("resource version = %d, want 2 after an explicit bump", got.ResourceVersion)
	}
	if got.Bump {
		t.Error("stored record still reports Bump, want the request flag dropped")
	}

	clk.Advance(time.Minute)
	plain := mustPut(t, r, sampleApp("nginx"))
	if plain.ResourceVersion != 2 {
		t.Errorf("resource version = %d, want 2 (Bump is not a stored column)",
			plain.ResourceVersion)
	}
}

// TestPutRejectsMissingIDAndState: neither field has a usable default. An empty
// id cannot address a row, and an empty state is not "not installed" — the
// panel model says an app that is not installed has no row at all, so a row
// must name the state it is in.
func TestPutRejectsMissingIDAndState(t *testing.T) {
	ctx := context.Background()
	r, db, _ := newRepo(t, testNodeID)

	if _, err := r.Put(ctx, appstorerepo.Record{State: appstorerepo.Running}); err == nil {
		t.Error("put without id succeeded, want an error")
	}
	if _, err := r.Put(ctx, appstorerepo.Record{ID: "   "}); err == nil {
		t.Error("put with a blank id succeeded, want an error")
	}
	bad := sampleApp("nginx")
	bad.State = "half_installed"
	if _, err := r.Put(ctx, bad); err == nil {
		t.Error("put with an unknown state succeeded, want an error")
	}
	if n := countApps(t, db); n != 0 {
		t.Errorf("row count = %d, want 0 (rejected writes must not insert)", n)
	}
}

// TestGetUnknownIsNotFound is the 404 the API answers with.
func TestGetUnknownIsNotFound(t *testing.T) {
	r, _, _ := newRepo(t, testNodeID)
	if _, err := r.Get(context.Background(), "missing"); err != nil {
		wantErr(t, err, appstorerepo.ErrNotFound)
	}
}

// TestListOrdersByID pins the list order (the merge key two node snapshots use)
// and that an empty ledger is an empty slice, not nil: the API must encode [].
func TestListOrdersByID(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newRepo(t, testNodeID)

	empty, err := r.List(ctx)
	if err != nil {
		t.Fatalf("list empty: %v", err)
	}
	if empty == nil {
		t.Error("List returned nil, want an empty slice")
	}
	if len(empty) != 0 {
		t.Errorf("empty list has %d rows, want 0", len(empty))
	}

	for _, id := range []string{"redis", "nginx", "php"} {
		mustPut(t, r, sampleApp(id))
	}
	got, err := r.List(ctx)
	if err != nil {
		t.Fatalf("list apps: %v", err)
	}
	want := []string{"nginx", "php", "redis"}
	if len(got) != len(want) {
		t.Fatalf("list returned %d rows, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Errorf("list[%d].ID = %q, want %q", i, got[i].ID, id)
		}
	}
}

// TestDeleteRemovesRowAndForgetsIt: uninstall drops the ledger row. A repeated
// delete is a 404, not a silent success, so the API cannot report "removed"
// twice.
func TestDeleteRemovesRowAndForgetsIt(t *testing.T) {
	ctx := context.Background()
	r, db, _ := newRepo(t, testNodeID)

	mustPut(t, r, sampleApp("nginx"))
	if err := r.Delete(ctx, "nginx"); err != nil {
		t.Fatalf("delete app: %v", err)
	}
	if n := countApps(t, db); n != 0 {
		t.Errorf("row count = %d, want 0", n)
	}
	if _, err := r.Get(ctx, "nginx"); err != nil {
		wantErr(t, err, appstorerepo.ErrNotFound)
	}
	if err := r.Delete(ctx, "nginx"); err != nil {
		wantErr(t, err, appstorerepo.ErrNotFound)
	}
}

// TestETagFormat pins the validator of agent-api §7.6: `"app:<id>:<rv>"`, with
// the quotes as part of the value. It moves on a bump and stays put on a read.
func TestETagFormat(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newRepo(t, testNodeID)

	if got, want := appstorerepo.AppETag("nginx", 7), `"app:nginx:7"`; got != want {
		t.Errorf("AppETag = %s, want %s", got, want)
	}

	rec := mustPut(t, r, sampleApp("nginx"))
	before := rec.ETag()
	read, err := r.Get(ctx, "nginx")
	if err != nil {
		t.Fatalf("get app: %v", err)
	}
	if read.ETag() != before {
		t.Errorf("read ETag = %s, want %s", read.ETag(), before)
	}

	upgrade := sampleApp("nginx")
	upgrade.Version = "1.28.0"
	bumped := mustPut(t, r, upgrade)
	if want := `"app:nginx:2"`; bumped.ETag() != want {
		t.Errorf("ETag after upgrade = %s, want %s", bumped.ETag(), want)
	}
}

// TestConcurrentSameVersionPutDoesNotBump is the concurrency rule the node
// database makes easy: one connection, one transaction per Put, so eight
// callers writing the same version serialise and the counter still ends at 1.
// If Put were read-then-write outside a transaction, several of these would
// each add a version and every client's ETag would be stale.
func TestConcurrentSameVersionPutDoesNotBump(t *testing.T) {
	ctx := context.Background()
	r, db, _ := newRepo(t, testNodeID)
	mustPut(t, r, sampleApp("nginx"))

	const callers = 8
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Put(ctx, sampleApp("nginx")); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		t.Errorf("concurrent put: %v", err)
	}

	got, err := r.Get(ctx, "nginx")
	if err != nil {
		t.Fatalf("get app: %v", err)
	}
	if got.ResourceVersion != 1 {
		t.Errorf("resource version = %d after %d same-version puts, want 1",
			got.ResourceVersion, callers)
	}
	if n := countApps(t, db); n != 1 {
		t.Errorf("row count = %d, want 1", n)
	}
}
