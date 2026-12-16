package composerepo

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

func openTestRepo(t *testing.T) *Repo {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db.SQL(), func() time.Time {
		return time.Unix(1700000000, 0).UTC()
	})
}

func TestRepoUpsertGetAndList(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	if _, err := r.Get(ctx, "halo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing get = %v, want ErrNotFound", err)
	}
	if err := r.Upsert(ctx, Record{Project: "halo", Dir: "/srv/halo", Source: SourceCustom}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, "halo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Project != "halo" || got.Dir != "/srv/halo" || got.Source != SourceCustom {
		t.Fatalf("record = %+v", got)
	}
	if !got.CreatedAt.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("created = %v", got.CreatedAt)
	}
	// A second write updates the directory/source but keeps created_at.
	now := time.Unix(1700000100, 0).UTC()
	r.now = func() time.Time { return now }
	if err := r.Upsert(ctx, Record{Project: "halo", Dir: "/srv/halo2", Source: SourceDefault}); err != nil {
		t.Fatal(err)
	}
	got, err = r.Get(ctx, "halo")
	if err != nil || got.Dir != "/srv/halo2" || got.Source != SourceDefault {
		t.Fatalf("updated = %+v err=%v", got, err)
	}
	if !got.CreatedAt.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("created_at changed on upsert: %v", got.CreatedAt)
	}
	list, err := r.List(ctx)
	if err != nil || len(list) != 1 || list[0].Project != "halo" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
}

func TestRepoUniqueDirectoryAndDelete(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	if err := r.Upsert(ctx, Record{Project: "a", Dir: "/srv/a", Source: SourceCustom}); err != nil {
		t.Fatal(err)
	}
	if err := r.Upsert(ctx, Record{Project: "b", Dir: "/srv/a", Source: SourceCustom}); err == nil {
		t.Fatal("two projects shared one directory")
	}
	if err := r.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted get = %v", err)
	}
	// Deleting an absent row is idempotent: removal can run twice.
	if err := r.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestRepoRejectsInvalidSource(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	if err := r.Upsert(ctx, Record{Project: "x", Dir: "/srv/x", Source: "discovered"}); err == nil {
		t.Fatal("invalid source accepted")
	}
}
