package agentcore

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/firewallstate"
)

const testRuleMarker = "saopanel:0123456789abcdef"

func testRuleMetaNow() time.Time {
	return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
}

func newTestRuleMetaStore(t *testing.T) (*firewallRuleMetaStore, time.Time) {
	t.Helper()
	now := testRuleMetaNow()
	return newFirewallRuleMetaStore(t.TempDir(), func() time.Time { return now }), now
}

func TestFirewallRuleMetaSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	now := testRuleMetaNow()
	first := newFirewallRuleMetaStore(root, func() time.Time { return now })
	meta := firewallstate.NewRuleMeta(testRuleMarker, "group-1", "iptables", "web", now)
	if err := first.Upsert(meta); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	// A second store over the same root is a process restart: the file is the
	// only thing that survives.
	second := newFirewallRuleMetaStore(root, func() time.Time { return now.Add(time.Hour) })
	doc, err := second.Load()
	if err != nil {
		t.Fatalf("load after restart: %v", err)
	}
	if len(doc.Rules) != 1 {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	rule := doc.Rules[0]
	if rule.Marker != testRuleMarker || rule.Note != "web" || rule.GroupID != "group-1" ||
		rule.Backend != "iptables" {
		t.Fatalf("rule = %+v", rule)
	}
	if !rule.CreatedAt.Equal(now) {
		t.Fatalf("created_at = %v, want %v", rule.CreatedAt, now)
	}
	info, err := os.Stat(filepath.Join(root, "state", "firewall", "rules.json"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %v, want 0600", mode)
	}
}

func TestFirewallRuleMetaStatusWriteBackOnlyChanges(t *testing.T) {
	store, now := newTestRuleMetaStore(t)
	if err := store.Upsert(firewallstate.NewRuleMeta(testRuleMarker, "g", "iptables", "", now)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.RecordStatuses(map[string]string{
		testRuleMarker: firewallstate.StatusUnknown,
	}); err != nil {
		t.Fatalf("status: %v", err)
	}
	before, err := os.Stat(filepath.Join(store.root, "state", "firewall", "rules.json"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := store.RecordStatuses(map[string]string{
		testRuleMarker: firewallstate.StatusUnknown,
	}); err != nil {
		t.Fatalf("same status: %v", err)
	}
	after, err := os.Stat(filepath.Join(store.root, "state", "firewall", "rules.json"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("unchanged status rewrote the metadata file")
	}
	if err := store.RecordStatuses(map[string]string{
		testRuleMarker: firewallstate.StatusUnused,
	}); err != nil {
		t.Fatalf("status change: %v", err)
	}
	doc, err := store.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if doc.Rules[0].Status != firewallstate.StatusUnused || doc.Rules[0].StatusAt == nil {
		t.Fatalf("rule = %+v", doc.Rules[0])
	}
}

func TestFirewallRuleMetaRemoveAndIndex(t *testing.T) {
	now := testRuleMetaNow()
	store := newFirewallRuleMetaStore(t.TempDir(), func() time.Time { return now })
	if err := store.Upsert(firewallstate.NewRuleMeta(testRuleMarker, "g", "nftables", "x", now)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if got := store.Index()[testRuleMarker].Note; got != "x" {
		t.Fatalf("index note = %q", got)
	}
	if err := store.Remove(testRuleMarker); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if len(store.Index()) != 0 {
		t.Fatal("marker survived remove")
	}
	if err := store.Remove(testRuleMarker); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

func TestFirewallRuleMetaCorruptFileIsNotOverwritten(t *testing.T) {
	now := testRuleMetaNow()
	root := t.TempDir()
	path := filepath.Join(root, "state", "firewall", "rules.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	store := newFirewallRuleMetaStore(root, func() time.Time { return now })
	if err := store.Upsert(firewallstate.NewRuleMeta(testRuleMarker, "g", "iptables", "", now)); err == nil {
		t.Fatal("upsert clobbered a corrupt file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(raw) != "{not json" {
		t.Fatalf("corrupt file was rewritten: %q", raw)
	}
	if len(store.Index()) != 0 {
		t.Fatal("corrupt file produced index entries")
	}
}
