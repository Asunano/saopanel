package nodehub

// Registry-level tests: the durable row, the Hello upsert and the read views.
// The hub projections are covered in registry_hub_test.go, the home node in
// registry_home_test.go and the agent API address guard in
// registry_addr_test.go.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openTestStore(t *testing.T, path string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return db
}

func newTestRegistry(t *testing.T) (*Registry, *store.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.db")
	db := openTestStore(t, path)
	t.Cleanup(func() { _ = db.Close() })
	reg := NewRegistry(RegistryOptions{DB: db, Logger: testLogger()})
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	return reg, db, path
}

func testHello(id, name string) *protocol.Hello {
	return &protocol.Hello{
		Protocol: protocol.Version, NodeID: id, Name: name,
		Hostname: name + ".local", OS: "linux", Arch: "amd64",
		AgentVersion: "1.2.3",
	}
}

func TestRegistryPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "panel.db")
	db := openTestStore(t, path)

	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	reg := NewRegistry(RegistryOptions{DB: db, Logger: testLogger(), Now: func() time.Time { return clock }})
	if err := reg.Load(ctx); err != nil {
		t.Fatalf("load: %v", err)
	}
	rec, err := reg.AttachHello(ctx, testHello("node-1", "web-1"), "10.0.0.5")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if rec.Status != "active" || rec.Mode != "legacy_dual_source" {
		t.Fatalf("row = %+v, want active/legacy_dual_source", rec)
	}
	if rec.CredentialHash != "" || rec.CredentialEpoch != 0 || rec.CredentialPrefix != "" {
		t.Fatalf("legacy credentials must stay empty: %+v", rec)
	}
	if rec.LastSeenIP != "10.0.0.5" || rec.LastSeen == "" || rec.EnrolledAt == "" {
		t.Fatalf("machine facts not stored: %+v", rec)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// A panel restart is exactly this: a new store handle and a new registry
	// reading the same file. The row must still be there, offline in memory.
	db2 := openTestStore(t, path)
	defer db2.Close()
	reg2 := NewRegistry(RegistryOptions{DB: db2, Logger: testLogger()})
	if err := reg2.Load(ctx); err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reg2.Get("node-1")
	if !ok {
		t.Fatal("node row disappeared across restart")
	}
	if got.Name != "web-1" || got.Hostname != "web-1.local" || got.OS != "linux" || got.Arch != "amd64" {
		t.Fatalf("reloaded row = %+v", got)
	}
	if got.LastSeen != clock.Format(nodeTimeLayout) {
		t.Fatalf("last_seen = %q, want %q", got.LastSeen, clock.Format(nodeTimeLayout))
	}
	if got.Status != "active" {
		t.Fatalf("status = %q, want active", got.Status)
	}
	// Presence is a hub projection; with no session the row is offline.
	h := New(Options{Logger: testLogger(), Registry: reg2})
	list := h.List()
	if len(list) != 1 || list[0].Presence != "offline" || list[0].Status != "offline" {
		t.Fatalf("list after restart = %+v", list)
	}
	if list[0].Lifecycle != "active" {
		t.Fatalf("lifecycle = %q, want active", list[0].Lifecycle)
	}
}

func TestRegistryHelloUpsertPreservesPanelFields(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	created, err := reg.Create(ctx, CreateInput{
		NodeID: "node-1", Name: "panel-label", Hostname: "old",
		Labels: map[string]string{"env": "prod"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Status != "pending" || created.Mode != "native" {
		t.Fatalf("created = %+v, want pending/native", created)
	}

	rec, err := reg.AttachHello(ctx, testHello("node-1", "agent-name"), "127.0.0.1")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if rec.Name != "panel-label" {
		t.Fatalf("name = %q, Hello must not overwrite the panel label", rec.Name)
	}
	if rec.LabelsJSON != `{"env":"prod"}` {
		t.Fatalf("labels = %q, must be preserved", rec.LabelsJSON)
	}
	if rec.Mode != "native" {
		t.Fatalf("mode = %q, must be preserved", rec.Mode)
	}
	if rec.Status != "active" {
		t.Fatalf("status = %q, pending must become active", rec.Status)
	}
	if rec.Hostname != "agent-name.local" || rec.OS != "linux" || rec.AgentVersion != "1.2.3" {
		t.Fatalf("machine facts not upserted: %+v", rec)
	}

	// Same id again: still one row, not a duplicate.
	all := reg.List()
	if len(all) != 1 {
		t.Fatalf("rows = %d, want 1", len(all))
	}
}

func TestRegistryRejectsRetiredAndRevokedHello(t *testing.T) {
	reg, db, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.AttachHello(ctx, testHello("node-1", "web-1"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Retire(ctx, "node-1"); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if _, err := reg.AttachHello(ctx, testHello("node-1", "web-1"), "127.0.0.1"); !errors.Is(err, ErrNodeRetired) {
		t.Fatalf("attach retired = %v, want ErrNodeRetired", err)
	}
	rec, _ := reg.Get("node-1")
	if rec.Status != "retired" {
		t.Fatalf("retired row came back as %q", rec.Status)
	}

	if _, err := reg.AttachHello(ctx, testHello("node-2", "web-2"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`UPDATE nodes SET status = 'revoked' WHERE node_id = 'node-2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AttachHello(ctx, testHello("node-2", "web-2"), "127.0.0.1"); !errors.Is(err, ErrNodeRevoked) {
		t.Fatalf("attach revoked = %v, want ErrNodeRevoked", err)
	}
}

func TestRegistryListKeepsNodesSeparate(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	first := testHello("node-1", "web-1")
	first.OS, first.Arch = "linux", "amd64"
	second := testHello("node-2", "web-2")
	second.OS, second.Arch = "darwin", "arm64"
	for _, hello := range []*protocol.Hello{first, second} {
		if _, err := reg.AttachHello(ctx, hello, "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	rows := reg.List()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	got := map[string]NodeRecord{}
	for _, rec := range rows {
		got[rec.NodeID] = rec
	}
	if got["node-1"].Hostname != "web-1.local" || got["node-1"].OS != "linux" || got["node-1"].Arch != "amd64" {
		t.Fatalf("node-1 = %+v", got["node-1"])
	}
	if got["node-2"].Hostname != "web-2.local" || got["node-2"].OS != "darwin" || got["node-2"].Arch != "arm64" {
		t.Fatalf("node-2 = %+v", got["node-2"])
	}
}
