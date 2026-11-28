package callids

import (
	"testing"

	"saopanel/internal/ai/client"
)

// TestNormalizeMintsAndDeduplicates: ids are assigned before history is written,
// preserve the model's order, and never collide with an older call.
func TestNormalizeMintsAndDeduplicates(t *testing.T) {
	used := map[string]bool{"call_1": true}
	in := []client.ToolCall{
		{ID: "", Name: "file.read"},
		{ID: "call_1", Name: "file.write"},
		{ID: "abc", Name: "file.read"},
		{ID: "call_1", Name: "file.write"},
	}
	out := Normalize(in, used)
	if len(out) != len(in) {
		t.Fatalf("len = %d, want %d", len(out), len(in))
	}
	seen := map[string]bool{}
	for i, call := range out {
		if call.ID == "" {
			t.Fatalf("call %d has an empty id", i)
		}
		if seen[call.ID] {
			t.Fatalf("duplicate id %q", call.ID)
		}
		seen[call.ID] = true
		if call.Name != in[i].Name {
			t.Fatalf("call %d name = %q, want %q", i, call.Name, in[i].Name)
		}
	}
	if seen["call_1"] {
		t.Fatal("rewrote an id that was already used in history")
	}
	if !seen["abc"] {
		t.Fatal("rewrote a valid unique model id")
	}
	if in[0].ID != "" {
		t.Fatal("Normalize mutated the caller's slice")
	}
	if !used["call_1"] {
		t.Fatal("Normalize lost the existing id")
	}
}

// TestNormalizeLeavesUniqueIDsAlone.
func TestNormalizeLeavesUniqueIDsAlone(t *testing.T) {
	used := map[string]bool{}
	in := []client.ToolCall{{ID: "abc", Name: "file.read"}, {ID: "def", Name: "file.write"}}
	out := Normalize(in, used)
	if out[0].ID != "abc" || out[1].ID != "def" {
		t.Fatalf("ids = %q, %q", out[0].ID, out[1].ID)
	}
}
