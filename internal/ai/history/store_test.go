package history

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func testStore(t *testing.T, now time.Time) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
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
	hs, err := New(Options{DB: db.SQL(), Writer: w, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

func TestSaveGetListDelete(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	hs := testStore(t, now)
	ctx := context.Background()
	conv := Conversation{
		Summary: Summary{ID: "sess_test", Title: "检查服务器", Preview: "内存偏高", Model: "m", Provider: "p"},
		Items: []Item{
			{ID: 1, Role: "user", Text: "检查服务器"},
			{ID: 2, Role: "tool", Name: "host.info", Args: `{}`, Status: "ok", Text: `{"load":0.1}`},
			{ID: 3, Role: "assistant", Text: "内存偏高"},
		},
	}
	if err := hs.Save(ctx, conv); err != nil {
		t.Fatal(err)
	}
	got, err := hs.Get(ctx, "sess_test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "检查服务器" || len(got.Items) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got.CreatedAt != now.UnixMilli() || got.UpdatedAt != now.UnixMilli() {
		t.Fatalf("timestamps = %d/%d", got.CreatedAt, got.UpdatedAt)
	}
	if len(got.Messages) != 2 || got.Messages[0].Content != "检查服务器" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	list, err := hs.List(ctx, 10)
	if err != nil || len(list) != 1 || list[0].ID != "sess_test" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	// A save with a zero CreatedAt keeps the original creation timestamp and
	// refreshes only updated_at.
	later := now.Add(time.Minute)
	hs.now = func() time.Time { return later }
	if err := hs.Save(ctx, Conversation{Summary: Summary{ID: "sess_test", Title: "改名"}}); err != nil {
		t.Fatal(err)
	}
	got, _ = hs.Get(ctx, "sess_test")
	if got.CreatedAt != now.UnixMilli() || got.UpdatedAt != later.UnixMilli() {
		t.Fatalf("update timestamps = %d/%d", got.CreatedAt, got.UpdatedAt)
	}
	if err := hs.Delete(ctx, "sess_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := hs.Get(ctx, "sess_test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete = %v", err)
	}
}

func TestMessageHistoryIsBoundedAndTextOnly(t *testing.T) {
	items := []Item{
		{Role: "user", Text: "one"},
		{Role: "tool", Text: "raw tool output"},
		{Role: "assistant", Text: "two"},
		{Role: "user", Text: "three"},
	}
	got := MessageHistory(items, 2, 1000)
	if len(got) != 2 || got[0].Content != "two" || got[1].Content != "three" {
		t.Fatalf("messages = %+v", got)
	}
	if got := MessageHistory(items, 0, 5); len(got) != 1 || got[0].Content != "three" {
		t.Fatalf("tiny messages = %+v", got)
	}
}
