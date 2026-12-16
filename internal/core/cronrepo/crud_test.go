package cronrepo_test

// CRUD and the user-edit half of the version contract: Create starts at 1,
// Update and Delete are addressed by id, and a background run record is not
// lost by an edit.

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/cronrepo"
)

// TestP4CronCreateRoundTrip stores a definition and reads every field back.
func TestP4CronCreateRoundTrip(t *testing.T) {
	r, db, clk := newRepo(t)
	created := mustCreate(t, r, sampleTask("nightly"))

	if created.ResourceVersion != 1 {
		t.Errorf("created resource_version = %d, want 1", created.ResourceVersion)
	}
	if !created.CreatedAt.Equal(clk.Now()) || !created.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("created/updated_at = %v/%v, want %v",
			created.CreatedAt, created.UpdatedAt, clk.Now())
	}
	if !created.LastRunAt.IsZero() || created.LastStatus != "" ||
		created.LastJobID != "" || created.LastBootID != "" {
		t.Errorf("a fresh task reports a run: %+v", created)
	}
	if got, want := created.ETag(), `"cron:nightly:1"`; got != want {
		t.Errorf("ETag = %s, want %s", got, want)
	}

	stored := getTask(t, r, "nightly")
	if stored.Name != "task nightly" || stored.Expr != "0 3 * * *" ||
		stored.Command != "/usr/local/bin/backup --quiet" {
		t.Errorf("stored definition = %+v", stored)
	}
	if stored.Type != cronrepo.TypeShell || stored.Params != "{}" {
		t.Errorf("type/params = %q/%q, want shell/{}", stored.Type, stored.Params)
	}
	if stored.Backend != cronrepo.BackendInternal || stored.Overlap != cronrepo.OverlapSkip {
		t.Errorf("backend/overlap = %q/%q, want internal/skip", stored.Backend, stored.Overlap)
	}
	if !stored.Enabled || stored.CatchUp || stored.TimeoutSec != 600 {
		t.Errorf("enabled/catch_up/timeout = %v/%v/%d, want true/false/600",
			stored.Enabled, stored.CatchUp, stored.TimeoutSec)
	}
	if stored.RunAs != cronrepo.RunAsService {
		t.Errorf("run_as = %q, want %q", stored.RunAs, cronrepo.RunAsService)
	}
	if !stored.NextRunAt.Equal(fixtureNext) {
		t.Errorf("next_run_at = %v, want %v", stored.NextRunAt, fixtureNext)
	}

	nodeID, rv := readOwnership(t, db, "nightly")
	if nodeID != testNodeID || rv != 1 {
		t.Errorf("stored node_id/rv = %q/%d, want %q/1", nodeID, rv, testNodeID)
	}
}

// TestP4CronCreateOwnsVersionAndTimestamps puts the repository-owned fields in
// the caller's request; Create must ignore them. The ownership column has no
// Task field at all, which is the stronger form of the same rule.
func TestP4CronCreateOwnsVersionAndTimestamps(t *testing.T) {
	r, db, clk := newRepo(t)
	task := sampleTask("owned")
	task.ResourceVersion = 9
	task.CreatedAt = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	task.UpdatedAt = time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	task.LastRunAt = time.Date(2020, 1, 3, 0, 0, 0, 0, time.UTC)
	task.LastStatus = "failed"
	task.LastJobID = "job-old"
	task.LastBootID = "boot-old"

	created := mustCreate(t, r, task)
	if created.ResourceVersion != 1 {
		t.Errorf("resource_version = %d, want 1 (repository-owned)", created.ResourceVersion)
	}
	if !created.CreatedAt.Equal(clk.Now()) || !created.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("timestamps = %v/%v, want %v", created.CreatedAt, created.UpdatedAt, clk.Now())
	}
	if !created.LastRunAt.IsZero() || created.LastStatus != "" ||
		created.LastJobID != "" || created.LastBootID != "" {
		t.Errorf("create kept caller run state: %+v", created)
	}
	nodeID, rv := readOwnership(t, db, "owned")
	if nodeID != testNodeID || rv != 1 {
		t.Errorf("stored node_id/rv = %q/%d, want %q/1", nodeID, rv, testNodeID)
	}
}

// TestP4CronCreateDuplicateIsExists: a POST must not silently replace a task;
// the duplicate is the typed ErrExists and the stored row is untouched.
func TestP4CronCreateDuplicateIsExists(t *testing.T) {
	r, db, _ := newRepo(t)
	mustCreate(t, r, sampleTask("dup"))

	second := sampleTask("dup")
	second.Name = "replaced"
	_, err := r.Create(context.Background(), second)
	wantErr(t, err, cronrepo.ErrExists)
	if n := countTasks(t, db); n != 1 {
		t.Errorf("rows after duplicate create = %d, want 1", n)
	}
	if stored := getTask(t, r, "dup"); stored.Name != "task dup" {
		t.Errorf("name after duplicate create = %q, want the original", stored.Name)
	}
}

// TestP4CronCreateRejectsBadDefinitions pins what the repository refuses before
// a row exists. An empty expr or a backend nobody documented would make the row
// unreadable to the scheduler, which is worse than a failed write.
func TestP4CronCreateRejectsBadDefinitions(t *testing.T) {
	cases := map[string]func(*cronrepo.Task){
		"missing id":      func(tk *cronrepo.Task) { tk.ID = "" },
		"blank expr":      func(tk *cronrepo.Task) { tk.Expr = "  " },
		"unknown backend": func(tk *cronrepo.Task) { tk.Backend = "cron" },
		"unknown overlap": func(tk *cronrepo.Task) { tk.Overlap = "queue" },
		"unknown run_as":  func(tk *cronrepo.Task) { tk.RunAs = "nobody" },
		"invalid params":  func(tk *cronrepo.Task) { tk.Params = "{" },
		"space in id":     func(tk *cronrepo.Task) { tk.ID = "a b" },
		"quote in id":     func(tk *cronrepo.Task) { tk.ID = `a"b` },
		"overlong id":     func(tk *cronrepo.Task) { tk.ID = strings.Repeat("a", 65) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r, db, _ := newRepo(t)
			task := sampleTask("bad")
			mutate(&task)
			if _, err := r.Create(context.Background(), task); err == nil {
				t.Fatalf("create accepted an invalid task")
			}
			if n := countTasks(t, db); n != 0 {
				t.Errorf("rows after rejected create = %d, want 0", n)
			}
		})
	}
}

// TestP4CronGetUnknownIsNotFound: the API answers 404 with a typed error, not a
// bare sql.ErrNoRows.
func TestP4CronGetUnknownIsNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	_, err := r.Get(context.Background(), "missing")
	wantErr(t, err, cronrepo.ErrNotFound)
}

// TestP4CronListNewestFirst: the tasks page is ordered by definition recency,
// with the id as the stable tie-break when the injected clock does not move.
func TestP4CronListNewestFirst(t *testing.T) {
	r, _, clk := newRepo(t)
	mustCreate(t, r, sampleTask("a"))
	clk.Advance(time.Second)
	mustCreate(t, r, sampleTask("b"))
	clk.Advance(time.Second)
	mustCreate(t, r, sampleTask("c"))

	list, err := r.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := []string{list[0].ID, list[1].ID, list[2].ID}
	want := []string{"c", "b", "a"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("list order = %v, want %v", got, want)
		}
	}
}

// TestP4CronListEmptyIsNotNil keeps the JSON encoding of an empty list an array.
func TestP4CronListEmptyIsNotNil(t *testing.T) {
	r, _, _ := newRepo(t)
	list, err := r.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if list == nil {
		t.Fatal("empty list is nil, want an empty slice")
	}
	if len(list) != 0 {
		t.Errorf("empty list has %d rows, want 0", len(list))
	}
}

// TestP4CronUpdateBumpsVersionAndKeepsRunState is the core edit contract: one
// version step, created_at fixed, and the scheduler's run record preserved.
func TestP4CronUpdateBumpsVersionAndKeepsRunState(t *testing.T) {
	r, _, clk := newRepo(t)
	created := mustCreate(t, r, sampleTask("edit"))
	runAt := clk.Now()
	nextAfterRun := fixtureNext.Add(24 * time.Hour)
	if err := r.MarkRun(context.Background(), "edit", "submitted", "job-1", runAt, nextAfterRun); err != nil {
		t.Fatalf("mark run: %v", err)
	}

	clk.Advance(time.Minute)
	stored := getTask(t, r, "edit")
	stored.Name = "renamed"
	stored.Expr = "30 4 * * *"
	stored.Command = "/bin/true"
	stored.TimeoutSec = 30
	updated, err := r.Update(context.Background(), stored)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.ResourceVersion != 2 {
		t.Errorf("resource_version after update = %d, want 2", updated.ResourceVersion)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at moved: %v -> %v", created.CreatedAt, updated.CreatedAt)
	}
	if !updated.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("updated_at = %v, want %v", updated.UpdatedAt, clk.Now())
	}
	if updated.Name != "renamed" || updated.Expr != "30 4 * * *" ||
		updated.Command != "/bin/true" || updated.TimeoutSec != 30 {
		t.Errorf("update did not store the definition: %+v", updated)
	}
	if updated.LastStatus != "submitted" || updated.LastJobID != "job-1" ||
		!updated.LastRunAt.Equal(runAt) {
		t.Errorf("update lost the run record: %+v", updated)
	}
	if !updated.NextRunAt.Equal(nextAfterRun) {
		t.Errorf("next_run_at = %v, want the scheduler's %v", updated.NextRunAt, nextAfterRun)
	}
	if got, want := updated.ETag(), `"cron:edit:2"`; got != want {
		t.Errorf("ETag = %s, want %s", got, want)
	}

	second, err := r.Update(context.Background(), updated)
	if err != nil {
		t.Fatalf("second update: %v", err)
	}
	if second.ResourceVersion != 3 {
		t.Errorf("resource_version after second update = %d, want 3", second.ResourceVersion)
	}
}

// TestP4CronUpdateUnknownIsNotFound: an If-Match PUT for a deleted task is 404,
// not a silent insert.
func TestP4CronUpdateUnknownIsNotFound(t *testing.T) {
	r, db, _ := newRepo(t)
	_, err := r.Update(context.Background(), sampleTask("ghost"))
	wantErr(t, err, cronrepo.ErrNotFound)
	if n := countTasks(t, db); n != 0 {
		t.Errorf("rows after update of a ghost = %d, want 0", n)
	}
}

// TestP4CronDeleteRemovesAndForgets: a repeated DELETE is a 404, so the API can
// tell an idempotent retry from a task that never existed.
func TestP4CronDeleteRemovesAndForgets(t *testing.T) {
	r, db, _ := newRepo(t)
	mustCreate(t, r, sampleTask("gone"))

	if err := r.Delete(context.Background(), "gone"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := countTasks(t, db); n != 0 {
		t.Errorf("rows after delete = %d, want 0", n)
	}
	_, err := r.Get(context.Background(), "gone")
	wantErr(t, err, cronrepo.ErrNotFound)
	err = r.Delete(context.Background(), "gone")
	wantErr(t, err, cronrepo.ErrNotFound)
}

// TestP4CronDeleteUnknownIsNotFound names the sentinel for a delete that
// matched nothing.
func TestP4CronDeleteUnknownIsNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	wantErr(t, r.Delete(context.Background(), "missing"), cronrepo.ErrNotFound)
}
