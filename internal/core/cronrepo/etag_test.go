package cronrepo_test

// ETag derivation: the API's validator is a quoted strong validator carrying the
// resource_version (agent-api §9.5).

import (
	"context"
	"testing"

	"saopanel/internal/core/cronrepo"
)

// TestP4CronETagFormat pins the exact string the HTTP layer writes into
// ETag/If-Match, quotes included.
func TestP4CronETagFormat(t *testing.T) {
	if got, want := cronrepo.CronETag("backup-nightly", 3), `"cron:backup-nightly:3"`; got != want {
		t.Errorf("CronETag = %s, want %s", got, want)
	}
	task := cronrepo.Task{ID: "backup-nightly", ResourceVersion: 3}
	if got, want := task.ETag(), `"cron:backup-nightly:3"`; got != want {
		t.Errorf("Task.ETag = %s, want %s", got, want)
	}
}

// TestP4CronETagFollowsVersion: a user edit moves the validator, a background
// write does not.
func TestP4CronETagFollowsVersion(t *testing.T) {
	r, _, _ := newRepo(t)
	created := mustCreate(t, r, sampleTask("etag"))
	if got, want := created.ETag(), `"cron:etag:1"`; got != want {
		t.Errorf("fresh ETag = %s, want %s", got, want)
	}

	if err := r.SetLastRun(context.Background(), "etag", created.CreatedAt, "submitted", "job-1"); err != nil {
		t.Fatalf("set last run: %v", err)
	}
	if got := getTask(t, r, "etag").ETag(); got != created.ETag() {
		t.Errorf("a background write changed the ETag: %s -> %s", created.ETag(), got)
	}

	stored := getTask(t, r, "etag")
	stored.Name = "renamed"
	updated, err := r.Update(context.Background(), stored)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, want := updated.ETag(), `"cron:etag:2"`; got != want {
		t.Errorf("ETag after edit = %s, want %s", got, want)
	}
}
