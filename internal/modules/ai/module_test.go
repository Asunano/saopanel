package ai_test

// The off switch, end to end at the registry level: 08 §6 ⑥ says turning the
// module off must remove its menu entry, its tools and its endpoint. The
// endpoint part is the registry's HTTPHandlers(), so that is what this asserts —
// mounting is what api does with this map.

import (
	"testing"

	"saopanel/internal/modules"
	aipkg "saopanel/internal/modules/ai"

	"saopanel/internal/core/registry"
)

func build(t *testing.T, aiDeps aipkg.Deps) *registry.Registry {
	t.Helper()
	reg := registry.New()
	if err := modules.Register(reg, modules.Deps{AI: aiDeps}); err != nil {
		t.Fatalf("register: %v", err)
	}
	return reg
}

func TestAIDisabledRemovesEndpointAndMenu(t *testing.T) {
	reg := build(t, aipkg.Deps{})

	if _, ok := reg.HTTPHandlers()["ai"]; !ok {
		t.Fatal("ai endpoint is not mounted while the module is on")
	}
	if len(reg.AllMenus()) != 16 {
		t.Fatalf("roster = %d, want 16 modules", len(reg.AllMenus()))
	}

	if err := reg.Disable("ai"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, ok := reg.HTTPHandlers()["ai"]; ok {
		t.Fatal("a disabled module must not contribute an endpoint")
	}
	// The roster still has 16 entries so /api/modules can explain the absence;
	// the SPA renders only enabled ones.
	if len(reg.AllMenus()) != 16 {
		t.Fatalf("roster after disable = %d, want 16", len(reg.AllMenus()))
	}
	for _, m := range reg.Menus() {
		if m.Name == "ai" {
			t.Fatal("disabled module still in the sidebar list")
		}
	}
}
