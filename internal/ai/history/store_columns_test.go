package history

// F4: an empty model or provider must not blank the stored columns.
//
// The browser saves its own snapshot of the transcript, and a chat whose
// provider was not picked sends two empty strings. The conversation would
// lose the name the sidebar shows, so the store keeps the old value.

import (
	"context"
	"testing"
	"time"
)

func TestEmptyModelKeepsTheStoredColumns(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	hs := testStore(t, now)
	ctx := context.Background()
	items := []Item{{ID: 1, Role: "user", Text: "巡检"}}
	if err := hs.Save(ctx, Conversation{
		Summary: Summary{ID: "sess_cols", Title: "巡检", Model: "claude-x", Provider: "p1"},
		Items:   items,
	}); err != nil {
		t.Fatal(err)
	}
	// A save that carries no model and no provider keeps both columns.
	if err := hs.Save(ctx, Conversation{
		Summary: Summary{ID: "sess_cols", Title: "巡检"},
		Items:   items,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := hs.Get(ctx, "sess_cols")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "claude-x" || got.Provider != "p1" {
		t.Fatalf("model/provider = %q/%q, want the stored ones kept", got.Model, got.Provider)
	}
	// A save that names another model replaces it: only an empty value is kept.
	if err := hs.Save(ctx, Conversation{
		Summary: Summary{ID: "sess_cols", Title: "巡检", Model: "gpt", Provider: "p2"},
		Items:   items,
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = hs.Get(ctx, "sess_cols")
	if got.Model != "gpt" || got.Provider != "p2" {
		t.Fatalf("model/provider = %q/%q, want the new ones", got.Model, got.Provider)
	}
}
