package docs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func testStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "docs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	now := time.Unix(1_700_000_000, 0)
	return New(db.SQL(), w, func() time.Time { return now }), ctx
}

func TestCreateAppendListAndDelete(t *testing.T) {
	s, ctx := testStore(t)
	d, err := s.Create(ctx, CreateInput{
		NodeID: "node-1", SiteID: "blog", Title: "升级 PHP",
		Goal: "升级到 8.3 并验证站点", Step: &Step{Title: "读取版本", Result: "8.2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID == "" || d.Status != Active || len(d.Steps) != 1 {
		t.Fatalf("doc = %+v", d)
	}
	blocked := Blocked
	updated, err := s.Update(ctx, d.ID, Patch{
		Status: &blocked, Blockers: ptr("等待维护窗口"),
		Step: &Step{Title: "预检", Result: "扩展缺失", DurationMS: 42},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != Blocked || len(updated.Steps) != 2 || updated.Steps[1].DurationMS != 42 {
		t.Fatalf("updated = %+v", updated)
	}
	list, err := s.List(ctx, Filter{SiteID: "blog", Status: Blocked})
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := s.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete = %v", err)
	}
}

func TestValidationRejectsBadStatusAndEmptyTitle(t *testing.T) {
	s, ctx := testStore(t)
	if _, err := s.Create(ctx, CreateInput{Title: "x", Status: "unknown"}); err == nil {
		t.Fatal("unknown status was accepted")
	}
	if _, err := s.Create(ctx, CreateInput{}); err == nil {
		t.Fatal("empty title was accepted")
	}
}

func ptr(v string) *string { return &v }
