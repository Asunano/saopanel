package firewallstate

import (
	"testing"
	"time"
)

func TestValidAndNormalizeMode(t *testing.T) {
	for _, mode := range []string{ModeAuto, ModeUFW, ModeIPTables, ModeIP6tables, ModeFirewalld, ModeNFTables} {
		if !ValidMode(mode) || NormalizeMode(mode) != mode {
			t.Fatalf("mode %q rejected", mode)
		}
	}
	for _, mode := range []string{"", "nftables", "IPTABLES", " auto "} {
		got := NormalizeMode(mode)
		if !ValidMode(got) {
			t.Fatalf("NormalizeMode(%q) = %q", mode, got)
		}
	}
	if ValidMode("pf") || ValidMode("") {
		t.Fatal("invalid mode accepted")
	}
}

func TestNormalizeStateKeepsOnlyValidHistory(t *testing.T) {
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	in := State{
		SchemaVersion: 99, Mode: "IPTABLES", UpdatedAt: now.Add(-time.Hour),
		LastSave: &SaveRecord{Backend: "iptables", Saved: true, At: now.Add(-time.Minute)},
	}
	out := Normalize(in, now)
	if out.SchemaVersion != SchemaVersion || out.Mode != ModeAuto {
		t.Fatalf("out = %+v", out)
	}
	if out.LastSave == nil || !out.LastSave.Saved || out.LastSave.Backend != "iptables" {
		t.Fatalf("last save = %+v", out.LastSave)
	}
	empty := Normalize(State{LastSave: &SaveRecord{}}, now)
	if empty.LastSave != nil {
		t.Fatalf("empty save record survived: %+v", empty.LastSave)
	}
}
