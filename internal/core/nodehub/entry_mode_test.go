package nodehub

// Entry-mode repository tests: additive defaults on a Hello row, set/read
// through both Registry and the NodeView projection, and persistence across a
// Registry reload.

import (
	"context"
	"errors"
	"testing"
)

func attachTestNode(t *testing.T, reg *Registry, id string) {
	t.Helper()
	if _, err := reg.AttachHello(context.Background(), testHello(id, id), "127.0.0.1"); err != nil {
		t.Fatalf("attach %s: %v", id, err)
	}
}

// reloadTestRegistry is the restart path: a new handle on the same file plus
// Load, exactly as cmd/saopanel/node_registry.go does at startup.
func reloadTestRegistry(t *testing.T, path string) *Registry {
	t.Helper()
	db := openTestStore(t, path)
	t.Cleanup(func() { _ = db.Close() })
	reg := NewRegistry(RegistryOptions{DB: db, Logger: testLogger()})
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry: %v", err)
	}
	return reg
}

func TestEntryModeDefaultsAndSetRead(t *testing.T) {
	ctx := context.Background()
	reg, db, path := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")

	rec, ok := reg.Get("node-1")
	if !ok {
		t.Fatal("attached node missing from registry")
	}
	if rec.APITransport != APITransportLoopback || rec.EntryMode != EntryModeRelay {
		t.Fatalf("defaults = transport %q entry %q, want loopback/relay", rec.APITransport, rec.EntryMode)
	}
	if rec.PublicURL != "" || rec.ControlPanelID != "" || rec.WriterPanelID != "" || rec.WriterEpoch != 0 {
		t.Fatalf("P8 defaults not empty/zero: %+v", rec)
	}
	settings, ok := reg.EntrySettings("node-1")
	if !ok || settings != (EntrySettings{Mode: EntryModeRelay}) {
		t.Fatalf("EntrySettings = %+v/%v, want relay with empty URL/control", settings, ok)
	}

	if err := reg.SetEntryMode(ctx, "node-1", EntryModeDirect, "https://node-b.example", "panel-b", ""); err != nil {
		t.Fatalf("set direct: %v", err)
	}
	got, _ := reg.Get("node-1")
	if got.EntryMode != EntryModeDirect || got.PublicURL != "https://node-b.example" || got.ControlPanelID != "panel-b" {
		t.Fatalf("after set = %+v", got)
	}
	settings, ok = reg.EntrySettings("node-1")
	if !ok || settings.Mode != EntryModeDirect ||
		settings.PublicURL != "https://node-b.example" || settings.ControlPanelID != "panel-b" {
		t.Fatalf("EntrySettings after set = %+v/%v", settings, ok)
	}

	// The durable row, not only the cache, carries the setting.
	var mode, url, control string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT entry_mode, COALESCE(public_url, ''), COALESCE(control_panel_id, '')
		 FROM nodes WHERE node_id = 'node-1'`).Scan(&mode, &url, &control); err != nil {
		t.Fatalf("read entry mode row: %v", err)
	}
	if mode != EntryModeDirect || url != "https://node-b.example" || control != "panel-b" {
		t.Fatalf("persisted entry mode = %q/%q/%q", mode, url, control)
	}

	// Restart: Load must bring the values back, not only the live cache.
	reg2 := reloadTestRegistry(t, path)
	if s, ok := reg2.EntrySettings("node-1"); !ok || s.Mode != EntryModeDirect || s.PublicURL != "https://node-b.example" {
		t.Fatalf("reloaded EntrySettings = %+v/%v", s, ok)
	}

	// A relay switch clears the direct-only URL/control rather than leaving a
	// stale public entry behind.
	if err := reg.SetEntryMode(ctx, "node-1", EntryModeRelay, "", "", ""); err != nil {
		t.Fatalf("set relay: %v", err)
	}
	s, _ := reg.EntrySettings("node-1")
	if s.Mode != EntryModeRelay || s.PublicURL != "" || s.ControlPanelID != "" {
		t.Fatalf("relay reset = %+v, want empty URL/control", s)
	}
}

func TestEntryModeNodeViewReadFields(t *testing.T) {
	ctx := context.Background()
	reg, _, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	if err := reg.SetEntryMode(ctx, "node-1", EntryModeDirect, "https://b.example", "panel-b", ""); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Logger: testLogger(), Registry: reg})
	list := h.List()
	if len(list) != 1 {
		t.Fatalf("List = %d rows, want 1", len(list))
	}
	v := list[0]
	if v.APITransport != APITransportLoopback || v.EntryMode != EntryModeDirect ||
		v.PublicURL != "https://b.example" || v.ControlPanelID != "panel-b" {
		t.Fatalf("NodeView routing fields = %+v", v)
	}
}

func TestEntryModeRejectsInvalidAndUnknown(t *testing.T) {
	ctx := context.Background()
	reg, _, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")

	if err := reg.SetEntryMode(ctx, "node-1", "prefer_direct", "https://x", "", ""); !errors.Is(err, ErrInvalidEntryMode) {
		t.Fatalf("invalid mode = %v, want ErrInvalidEntryMode", err)
	}
	if rec, _ := reg.Get("node-1"); rec.EntryMode != EntryModeRelay {
		t.Fatalf("invalid set changed row to %q", rec.EntryMode)
	}
	if err := reg.SetEntryMode(ctx, "ghost", EntryModeDirect, "https://x", "", ""); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown node = %v, want ErrNodeNotFound", err)
	}
}
