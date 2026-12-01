package skills

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func TestDefaultsAndSwitches(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "skills.db"))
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
	s := New(db.SQL(), w, func() time.Time { return time.Unix(1, 0) })
	list, err := s.List(ctx)
	if err != nil || len(list) != 5 {
		t.Fatalf("defaults = %d err=%v", len(list), err)
	}
	if !list[0].Enabled || !list[1].Enabled || list[2].Enabled {
		t.Fatalf("default enables = %+v", list)
	}
	next, err := s.Set(ctx, []Update{{ID: "deploy", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !next[2].Enabled {
		t.Fatalf("deploy not enabled: %+v", next[2])
	}
}

func TestFilterHidesOnlyDisabledScenarioTools(t *testing.T) {
	list := []aitools.Tool{
		{Name: "logs.query"}, {Name: "file.write"}, {Name: "docs.read"},
		{Name: "database.list"}, {Name: "sec.ports"},
	}
	got := Names(Filter(list, map[string]bool{
		"diagnose": true, "security": true, "deploy": false,
	}))
	for _, want := range []string{"logs.query", "docs.read", "database.list", "sec.ports"} {
		if !contains(got, want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if contains(got, "file.write") {
		t.Fatalf("deploy tool visible while deploy is off: %v", got)
	}
}

func Names(list []aitools.Tool) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
