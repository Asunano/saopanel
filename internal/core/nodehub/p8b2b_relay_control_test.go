package nodehub

// P8-4b2b repository tests: Host-based relay metadata and the operational
// control anchor. They pin the two invariants the HTTP layer relies on --
// one node per relay Host (by routing key, not raw text) and a control-anchor
// change that only releases this panel's own live writer lease.

import (
	"context"
	"errors"
	"testing"
)

func TestRelayHostPersistedNormalizedAndUnique(t *testing.T) {
	ctx := context.Background()
	reg, db, path := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	attachTestNode(t, reg, "node-2")

	if err := reg.SetEntryMode(ctx, "node-1", EntryModeRelay,
		"http://10.0.0.2:8080", "", "B.Example.COM:8443"); err != nil {
		t.Fatalf("set relay host: %v", err)
	}
	rec, _ := reg.Get("node-1")
	if rec.RelayHost != "b.example.com:8443" || rec.PublicURL != "http://10.0.0.2:8080" {
		t.Fatalf("relay row = %+v, want lowercase host and target URL", rec)
	}
	var host, url string
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(relay_host, ''), COALESCE(public_url, '') FROM nodes WHERE node_id = 'node-1'`).
		Scan(&host, &url); err != nil {
		t.Fatal(err)
	}
	if host != "b.example.com:8443" || url != "http://10.0.0.2:8080" {
		t.Fatalf("persisted %q/%q", host, url)
	}

	// Restart brings the Host back, not only the cache.
	reg2 := reloadTestRegistry(t, path)
	if got, _ := reg2.EntrySettings("node-1"); got.RelayHost != "b.example.com:8443" {
		t.Fatalf("reloaded relay host = %q", got.RelayHost)
	}

	// Same routing key with another port is still one Host.
	err := reg.SetEntryMode(ctx, "node-2", EntryModeRelay,
		"http://10.0.0.3:8080", "", "b.example.com")
	if !errors.Is(err, ErrRelayHostConflict) {
		t.Fatalf("duplicate host = %v, want ErrRelayHostConflict", err)
	}
	if rec, _ := reg.Get("node-2"); rec.RelayHost != "" {
		t.Fatalf("rejected duplicate changed node-2 to %q", rec.RelayHost)
	}

	// A direct save clears the Host, and Relay-Agent clears the target URL.
	if err := reg.SetEntryMode(ctx, "node-1", EntryModeDirect, "https://b.example.com", "", ""); err != nil {
		t.Fatalf("set direct: %v", err)
	}
	if rec, _ := reg.Get("node-1"); rec.RelayHost != "" || rec.PublicURL != "https://b.example.com" {
		t.Fatalf("direct row = %+v, want no relay host", rec)
	}
	if err := reg.SetEntryMode(ctx, "node-1", EntryModeRelay, "http://stale.example", "", ""); err != nil {
		t.Fatalf("set relay agent: %v", err)
	}
	if rec, _ := reg.Get("node-1"); rec.RelayHost != "" || rec.PublicURL != "" {
		t.Fatalf("relay-agent row = %+v, want empty host and URL", rec)
	}
}

func TestRelayHostLookupMatchesPortCaseAndTrailingDot(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	if err := reg.SetEntryMode(context.Background(), "node-1", EntryModeRelay,
		"http://10.0.0.2:8080", "", "relay-b.example.com"); err != nil {
		t.Fatal(err)
	}
	for _, inbound := range []string{
		"relay-b.example.com", "RELAY-B.EXAMPLE.COM:443", "relay-b.example.com.",
	} {
		entry, ok := reg.RelayHostNode(inbound)
		if !ok || entry.NodeID != "node-1" || entry.PublicURL != "http://10.0.0.2:8080" {
			t.Fatalf("lookup %q = %+v/%v", inbound, entry, ok)
		}
	}
	if _, ok := reg.RelayHostNode("other.example.com"); ok {
		t.Fatal("unknown Host resolved to a node")
	}
	// An empty relay_host is not an entry, so the master keeps its own router.
	if err := reg.SetEntryMode(context.Background(), "node-1", EntryModeRelay, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.RelayHostNode("relay-b.example.com"); ok {
		t.Fatal("a Relay-Agent row still owned its old Host")
	}
}

func TestControlAnchorReleasesOwnLeaseAndPersists(t *testing.T) {
	ctx := context.Background()
	reg, db, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	hub := New(Options{Logger: testLogger(), Registry: reg})
	if _, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL); err != nil {
		t.Fatal(err)
	}
	released, err := hub.SetControlAnchor(ctx, "node-1", "panel-b", "panel-a")
	if err != nil || !released {
		t.Fatalf("anchor = released %v err %v", released, err)
	}
	var control, holder string
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(control_panel_id, '') FROM nodes WHERE node_id = 'node-1'`).Scan(&control); err != nil {
		t.Fatal(err)
	}
	err = db.SQL().QueryRow(
		`SELECT holder_panel_id FROM node_writer_leases WHERE node_id = 'node-1'`).Scan(&holder)
	if err == nil {
		t.Fatalf("lease still held by %q", holder)
	}
	if control != "panel-b" {
		t.Fatalf("control panel = %q, want panel-b", control)
	}
	if view, _ := hub.View("node-1"); view.ControlPanelID != "panel-b" {
		t.Fatalf("view control panel = %q", view.ControlPanelID)
	}
}

func TestControlAnchorRejectsForeignLease(t *testing.T) {
	ctx := context.Background()
	reg, _, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	hub := New(Options{Logger: testLogger(), Registry: reg})
	if _, err := reg.AcquireWriterLease(ctx, "node-1", "panel-b", testLeaseTTL); err != nil {
		t.Fatal(err)
	}
	released, err := hub.SetControlAnchor(ctx, "node-1", "panel-c", "panel-a")
	if released || !errors.Is(err, ErrWriterLeaseConflict) {
		t.Fatalf("anchor = released %v err %v, want conflict", released, err)
	}
	wantConflict(t, err, LeaseConflictNotHolder, "panel-b", 1)
	if got, _ := reg.EntrySettings("node-1"); got.ControlPanelID != "" {
		t.Fatalf("conflict still persisted control panel %q", got.ControlPanelID)
	}
}

func TestControlAnchorWithoutLeasePersists(t *testing.T) {
	ctx := context.Background()
	reg, _, _ := newTestRegistry(t)
	attachTestNode(t, reg, "node-1")
	hub := New(Options{Logger: testLogger(), Registry: reg})
	released, err := hub.SetControlAnchor(ctx, "node-1", "panel-b", "panel-a")
	if err != nil || released {
		t.Fatalf("anchor = released %v err %v", released, err)
	}
	if got, _ := reg.EntrySettings("node-1"); got.ControlPanelID != "panel-b" {
		t.Fatalf("control panel = %q", got.ControlPanelID)
	}
	if _, err := hub.SetControlAnchor(ctx, "ghost", "panel-b", "panel-a"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown node = %v", err)
	}
	if _, err := hub.SetControlAnchor(ctx, "node-1", "", "panel-a"); !errors.Is(err, ErrPanelIDRequired) {
		t.Fatalf("empty panel = %v", err)
	}
}
