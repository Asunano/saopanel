package provider

import (
	"context"
	"testing"
)

func strPtr(s string) *string { return &s }
func int64Ptr(n int64) *int64 { return &n }

// TestModelSettingsRoundTrip: the four knobs survive Save/List/Get and a
// rekey without settings preserves them instead of resetting to defaults.
func TestModelSettingsRoundTrip(t *testing.T) {
	h := newHarness(t)
	in := sample()
	in.Settings = &SettingsPatch{
		Thinking:        strPtr("on"),
		ReasoningEffort: strPtr("max"),
		ContextTokens:   int64Ptr(262144),
		MaxOutputTokens: int64Ptr(16384),
	}
	saved, err := h.svc.Save(context.Background(), in)
	if err != nil {
		t.Fatalf("Save with settings: %v", err)
	}
	if saved.Thinking != "on" || saved.ReasoningEffort != "max" ||
		saved.ContextTokens != 262144 || saved.MaxOutputTokens != 16384 {
		t.Fatalf("saved settings = %+v", saved)
	}

	list, err := h.svc.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].Thinking != "on" || list[0].ContextTokens != 262144 {
		t.Fatalf("list settings = %+v", list)
	}

	// A rekey body carries no settings. The stored knobs must survive.
	rekey := sample()
	rekey.ID = saved.ID
	rekey.Key = "sk-rekey-ABCDEFGHIJKLMN5678"
	rekey.Enabled = &saved.Enabled
	if _, err := h.svc.Save(context.Background(), rekey); err != nil {
		t.Fatalf("rekey: %v", err)
	}
	got, err := h.svc.Get(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("Get after rekey: %v", err)
	}
	if got.Thinking != "on" || got.ReasoningEffort != "max" ||
		got.ContextTokens != 262144 || got.MaxOutputTokens != 16384 {
		t.Fatalf("rekey reset settings: %+v", got)
	}
	if got.KeyLast4 != "5678" {
		t.Fatalf("rekey did not update the key: %+v", got)
	}
}

// TestModelSettingsDefaults: a brand-new provider is auto/empty/0, which means
// the panel sends no model-control fields at all.
func TestModelSettingsDefaults(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Thinking != "auto" || saved.ReasoningEffort != "" ||
		saved.ContextTokens != 0 || saved.MaxOutputTokens != 0 {
		t.Fatalf("defaults = %+v", saved)
	}
}

// TestModelSettingsXHigh: providers that use the xhigh spelling must be able
// to persist it; max remains valid for providers that call their top tier max.
func TestModelSettingsXHigh(t *testing.T) {
	h := newHarness(t)
	in := sample()
	in.Settings = &SettingsPatch{ReasoningEffort: strPtr("xhigh")}
	saved, err := h.svc.Save(context.Background(), in)
	if err != nil {
		t.Fatalf("Save xhigh: %v", err)
	}
	if saved.ReasoningEffort != "xhigh" {
		t.Fatalf("reasoning_effort = %q, want xhigh", saved.ReasoningEffort)
	}
}

// TestModelSettingsValidation rejects values that would be silently ignored or
// produce an unbounded request.
func TestModelSettingsValidation(t *testing.T) {
	h := newHarness(t)
	cases := []SettingsPatch{
		{Thinking: strPtr("maybe")},
		{ReasoningEffort: strPtr("ultra")},
		{ContextTokens: int64Ptr(-1)},
		{ContextTokens: int64Ptr(1_000_001)},
		{MaxOutputTokens: int64Ptr(-1)},
		{MaxOutputTokens: int64Ptr(384_001)},
	}
	for _, tc := range cases {
		in := sample()
		in.Settings = &tc
		if _, err := h.svc.Save(context.Background(), in); err == nil {
			t.Fatalf("accepted invalid settings %+v", tc)
		}
	}
}
