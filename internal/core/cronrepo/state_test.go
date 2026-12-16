package cronrepo_test

// The background half of the contract: the scheduler's writes never move
// resource_version or updated_at, enable/disable does move the version, and the
// due sweep selects exactly the enabled internal tasks whose window arrived.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/cronrepo"
)

// TestP4CronSetLastRunDoesNotBump: recording the outcome of a run is not an
// edit a client holds an ETag for.
func TestP4CronSetLastRunDoesNotBump(t *testing.T) {
	r, _, clk := newRepo(t)
	created := mustCreate(t, r, sampleTask("last"))
	runAt := clk.Now()
	if err := r.SetLastRun(context.Background(), "last", runAt, "failed", "job-7"); err != nil {
		t.Fatalf("set last run: %v", err)
	}

	got := getTask(t, r, "last")
	if got.ResourceVersion != 1 {
		t.Errorf("resource_version = %d, want 1 (background write)", got.ResourceVersion)
	}
	if !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("updated_at moved: %v -> %v", created.UpdatedAt, got.UpdatedAt)
	}
	if got.LastStatus != "failed" || got.LastJobID != "job-7" || !got.LastRunAt.Equal(runAt) {
		t.Errorf("last run = %q/%q/%v, want failed/job-7/%v",
			got.LastStatus, got.LastJobID, got.LastRunAt, runAt)
	}
}

// TestP4CronSetNextDoesNotBump: the computed next fire time is scheduler state,
// not a definition change.
func TestP4CronSetNextDoesNotBump(t *testing.T) {
	r, _, clk := newRepo(t)
	task := sampleTask("next")
	task.NextRunAt = time.Time{}
	created := mustCreate(t, r, task)
	next := clk.Now().Add(90 * time.Minute)

	if err := r.SetNext(context.Background(), "next", next); err != nil {
		t.Fatalf("set next: %v", err)
	}
	got := getTask(t, r, "next")
	if got.ResourceVersion != 1 || !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("set next moved version/updated_at: rv=%d updated=%v",
			got.ResourceVersion, got.UpdatedAt)
	}
	if !got.NextRunAt.Equal(next) {
		t.Errorf("next_run_at = %v, want %v", got.NextRunAt, next)
	}
}

// TestP4CronMarkRunWritesBothAndDoesNotBump: one statement records the run and
// the next window, so a crash cannot leave a due task looking unrunnable.
func TestP4CronMarkRunWritesBothAndDoesNotBump(t *testing.T) {
	r, _, clk := newRepo(t)
	created := mustCreate(t, r, sampleTask("mark"))
	runAt := clk.Now()
	next := fixtureNext.Add(24 * time.Hour)

	if err := r.MarkRun(context.Background(), "mark", "submitted", "job-9", runAt, next); err != nil {
		t.Fatalf("mark run: %v", err)
	}
	got := getTask(t, r, "mark")
	if got.ResourceVersion != 1 || !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("mark run moved version/updated_at: rv=%d updated=%v",
			got.ResourceVersion, got.UpdatedAt)
	}
	if got.LastStatus != "submitted" || got.LastJobID != "job-9" ||
		!got.LastRunAt.Equal(runAt) || !got.NextRunAt.Equal(next) {
		t.Errorf("mark run stored %+v", got)
	}
}

// TestP4CronEnabledBumpsVersion: on/off is part of the definition, so it moves
// the version exactly once per call and leaves the scheduler's next_run_at
// alone (the scheduler recomputes it).
func TestP4CronEnabledBumpsVersion(t *testing.T) {
	r, _, clk := newRepo(t)
	mustCreate(t, r, sampleTask("toggle"))
	clk.Advance(time.Minute)

	off, err := r.Enabled(context.Background(), "toggle", false)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if off.ResourceVersion != 2 || off.Enabled {
		t.Errorf("after disable rv/enabled = %d/%v, want 2/false", off.ResourceVersion, off.Enabled)
	}
	if !off.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("updated_at = %v, want %v", off.UpdatedAt, clk.Now())
	}
	if !off.NextRunAt.Equal(fixtureNext) {
		t.Errorf("disable touched next_run_at: %v", off.NextRunAt)
	}

	clk.Advance(time.Minute)
	on, err := r.Enabled(context.Background(), "toggle", true)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if on.ResourceVersion != 3 || !on.Enabled {
		t.Errorf("after enable rv/enabled = %d/%v, want 3/true", on.ResourceVersion, on.Enabled)
	}
}

// TestP4CronDueSelectsEnabledInternalOnly: the sweep must not hand the agent a
// system task (the host crond's) or an unscheduled one (next_run_at 0 would be
// 1970, i.e. due on every tick).
func TestP4CronDueSelectsEnabledInternalOnly(t *testing.T) {
	r, _, clk := newRepo(t)
	now := clk.Now()
	mustCreate(t, r, taskDue("late", now.Add(-5*time.Minute)))
	mustCreate(t, r, taskDue("early", now.Add(-time.Hour)))

	future := sampleTask("future")
	future.NextRunAt = now.Add(time.Hour)
	mustCreate(t, r, future)

	disabled := taskDue("disabled", now.Add(-time.Hour))
	disabled.Enabled = false
	mustCreate(t, r, disabled)

	system := taskDue("system", now.Add(-time.Hour))
	system.Backend = cronrepo.BackendSystem
	mustCreate(t, r, system)

	unscheduled := sampleTask("unscheduled")
	unscheduled.NextRunAt = time.Time{}
	mustCreate(t, r, unscheduled)

	due, err := r.Due(context.Background(), now, 0)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 2 || due[0].ID != "early" || due[1].ID != "late" {
		t.Fatalf("due ids = %v, want [early late] in next_run_at order", dueIDs(due))
	}
	for _, task := range due {
		if task.Backend != cronrepo.BackendInternal || !task.Enabled {
			t.Errorf("due returned %s (backend %q enabled %v)", task.ID, task.Backend, task.Enabled)
		}
	}
}

// TestP4CronDueLimit: the tick caps how many runs it starts at once, and the
// cap keeps the soonest rows.
func TestP4CronDueLimit(t *testing.T) {
	r, _, clk := newRepo(t)
	now := clk.Now()
	mustCreate(t, r, taskDue("third", now.Add(-time.Minute)))
	mustCreate(t, r, taskDue("first", now.Add(-time.Hour)))
	mustCreate(t, r, taskDue("second", now.Add(-30*time.Minute)))

	due, err := r.Due(context.Background(), now, 2)
	if err != nil {
		t.Fatalf("due with limit: %v", err)
	}
	if len(due) != 2 || due[0].ID != "first" || due[1].ID != "second" {
		t.Fatalf("due ids with limit 2 = %v, want [first second]", dueIDs(due))
	}
}

// TestP4CronMarkBootOncePerBoot: a @reboot task runs once per boot, not once per
// agent start. The boot id is the distinction.
func TestP4CronMarkBootOncePerBoot(t *testing.T) {
	r, _, clk := newRepo(t)
	reboot := sampleTask("reboot")
	reboot.Expr = "@reboot"
	reboot.NextRunAt = time.Time{}
	created := mustCreate(t, r, reboot)
	mustCreate(t, r, sampleTask("clock"))

	off := sampleTask("reboot-off")
	off.Expr = "@reboot"
	off.Enabled = false
	mustCreate(t, r, off)

	due, err := r.ListDueBoot(context.Background(), "boot-1")
	if err != nil {
		t.Fatalf("list due boot: %v", err)
	}
	if len(due) != 1 || due[0].ID != "reboot" {
		t.Fatalf("due on a fresh boot = %v, want [reboot]", dueIDs(due))
	}

	runAt := clk.Now()
	if err := r.MarkBoot(context.Background(), "reboot", "boot-1", runAt); err != nil {
		t.Fatalf("mark boot: %v", err)
	}
	got := getTask(t, r, "reboot")
	if got.ResourceVersion != 1 || !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("mark boot moved version/updated_at: rv=%d updated=%v",
			got.ResourceVersion, got.UpdatedAt)
	}
	if got.LastBootID != "boot-1" || !got.LastRunAt.Equal(runAt) {
		t.Errorf("mark boot stored %q/%v, want boot-1/%v", got.LastBootID, got.LastRunAt, runAt)
	}

	sameBoot, err := r.ListDueBoot(context.Background(), "boot-1")
	if err != nil {
		t.Fatalf("list due boot (same): %v", err)
	}
	if len(sameBoot) != 0 {
		t.Errorf("same boot reran @reboot: %v", dueIDs(sameBoot))
	}
	newBoot, err := r.ListDueBoot(context.Background(), "boot-2")
	if err != nil {
		t.Fatalf("list due boot (new): %v", err)
	}
	if len(newBoot) != 1 || newBoot[0].ID != "reboot" {
		t.Errorf("new boot due = %v, want [reboot]", dueIDs(newBoot))
	}
}

// TestP4CronBackgroundWritesUnknownAreNotFound: a task deleted between the tick
// and the write must come back as the typed 404, not a silent no-op.
func TestP4CronBackgroundWritesUnknownAreNotFound(t *testing.T) {
	r, _, clk := newRepo(t)
	ctx := context.Background()
	now := clk.Now()
	writes := map[string]func() error{
		"set next":      func() error { return r.SetNext(ctx, "ghost", now) },
		"set last run":  func() error { return r.SetLastRun(ctx, "ghost", now, "failed", "job") },
		"mark run":      func() error { return r.MarkRun(ctx, "ghost", "failed", "job", now, now) },
		"mark boot":     func() error { return r.MarkBoot(ctx, "ghost", "boot-1", now) },
		"enable toggle": func() error { _, err := r.Enabled(ctx, "ghost", true); return err },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			wantErr(t, write(), cronrepo.ErrNotFound)
		})
	}
}

// taskDue is a sample task whose window is next, for the sweep tests.
func taskDue(id string, next time.Time) cronrepo.Task {
	task := sampleTask(id)
	task.NextRunAt = next
	return task
}

// dueIDs names the rows a sweep returned, so a failure reads as a list instead
// of a struct dump.
func dueIDs(tasks []cronrepo.Task) []string {
	out := make([]string, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, task.ID)
	}
	return out
}
