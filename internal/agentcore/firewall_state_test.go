package agentcore

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"saopanel/internal/firewallstate"
)

func TestFirewallStateStoreDefaultAndSetMode(t *testing.T) {
	root := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }
	store := newFirewallStateStore(root, now)
	if mode := store.Mode(); mode != firewallstate.ModeAuto {
		t.Fatalf("default mode = %q", mode)
	}
	previous, state, err := store.SetMode("ip6tables")
	if err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if previous != firewallstate.ModeAuto || state.Mode != "ip6tables" {
		t.Fatalf("previous/state = %q/%+v", previous, state)
	}
	reloaded := newFirewallStateStore(root, now)
	if mode := reloaded.Mode(); mode != "ip6tables" {
		t.Fatalf("reloaded mode = %q", mode)
	}
	if _, _, err := store.SetMode("nftables"); err != nil {
		t.Fatalf("nftables mode rejected: %v", err)
	}
	if _, _, err := store.SetMode("pf"); err == nil {
		t.Fatal("invalid mode was accepted")
	}
}

func TestFirewallStateStoreRecordSaveAndSnapshot(t *testing.T) {
	root := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }
	store := newFirewallStateStore(root, now)
	record := firewallstate.SaveRecord{Backend: "iptables", Attempted: true,
		Saved: true, Tool: "iptables-save", Path: "/etc/iptables/rules.v4", At: now()}
	if err := store.RecordSave(record); err != nil {
		t.Fatalf("RecordSave: %v", err)
	}
	last := store.LastSave()
	if last == nil || !last.Saved || last.Backend != "iptables" {
		t.Fatalf("last save = %+v", last)
	}
	path, err := store.SaveSnapshot("ufw-enable", []byte("Status: inactive\n"))
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "Status: inactive\n" {
		t.Fatalf("snapshot = %q err=%v", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("snapshot mode = %v", info.Mode())
		}
	}
	if filepath.Dir(path) != filepath.Join(root, "state", "firewall", "snapshots") {
		t.Fatalf("snapshot dir = %s", filepath.Dir(path))
	}
}

func TestFirewallStateStoreCorruptFileIsNotOverwritten(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state", "firewall", "state.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newFirewallStateStore(root, time.Now)
	if mode := store.Mode(); mode != firewallstate.ModeAuto {
		t.Fatalf("corrupt state mode = %q", mode)
	}
	if _, _, err := store.SetMode("ufw"); err == nil {
		t.Fatal("SetMode overwrote a corrupt state instead of reporting it")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "{not json" {
		t.Fatalf("state was overwritten: %q err=%v", raw, err)
	}
}
