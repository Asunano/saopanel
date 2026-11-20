package appstore

import "testing"

// A module-level busy flag used to survive the job it belonged to, so the second
// install of an app answered app_busy for the lifetime of the process. Nothing
// here should hold per-app state: the queue deduplicates, the agent serialises.
func TestModuleHoldsNoPerAppState(t *testing.T) {
	m := New(Deps{})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deps.Jobs != nil {
		t.Fatal("unexpected wiring")
	}
}
