package firewallstate

import (
	"strings"
	"testing"
	"time"
)

var metaNow = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

const metaMarker = "saopanel:0123456789abcdef"

func TestRuleMetaRoundTripNormalization(t *testing.T) {
	in := RuleDoc{SchemaVersion: RuleSchemaVersion, Rules: []RuleMeta{
		{Marker: strings.ToUpper(metaMarker), Backend: "IPTABLES", Note: "  web \n",
			Status: "NORMAL", CreatedAt: metaNow.Add(-time.Hour), UpdatedAt: metaNow},
		{Marker: "saopanel:nothex", Backend: "iptables", CreatedAt: metaNow},
		{Marker: "saopanel:fedcba9876543210", Backend: "nftables", CreatedAt: metaNow,
			Status: "bogus"},
		{Marker: metaMarker, Backend: "ufw", CreatedAt: metaNow, Note: "dup"},
	}}
	out := NormalizeRuleDoc(in, metaNow)
	if len(out.Rules) != 2 {
		t.Fatalf("rules = %+v", out.Rules)
	}
	first := out.Rules[0]
	if first.Marker != metaMarker || first.Backend != "ufw" || first.Note != "dup" {
		t.Fatalf("duplicate/lowercase normalization = %+v", first)
	}
	if first.Status != StatusUnknown {
		t.Fatalf("status = %q", first.Status)
	}
	second := out.Rules[1]
	if second.Status != StatusUnknown || second.Backend != "nftables" {
		t.Fatalf("second = %+v", second)
	}
	if out.UpdatedAt.IsZero() || out.SchemaVersion != RuleSchemaVersion {
		t.Fatalf("doc = %+v", out)
	}
}

func TestMarkerValidation(t *testing.T) {
	for _, bad := range []string{"", "saopanel:", "saopanel:0123456789ABCDEF",
		"saopanel:0123456789abcde", "saopanel:0123456789abcdef0", "0123456789abcdef"} {
		if ValidMarker(bad) {
			t.Fatalf("marker %q accepted", bad)
		}
	}
	if id, ok := MarkerID(metaMarker); !ok || id != "0123456789abcdef" {
		t.Fatalf("MarkerID = %q %v", id, ok)
	}
	if ValidMarker(metaMarker) != true {
		t.Fatal("valid marker rejected")
	}
}

func TestUpsertKeepsCreatedAtAndTracksStatus(t *testing.T) {
	doc := DefaultRuleDoc(metaNow)
	created := metaNow.Add(-2 * time.Hour)
	meta := NewRuleMeta(metaMarker, "group1", "iptables", "web", metaNow)
	meta.CreatedAt = created
	if !UpsertRule(&doc, meta, metaNow) {
		t.Fatal("upsert refused a valid record")
	}
	first := doc.Rules[0]
	if !first.CreatedAt.Equal(created) || !first.UpdatedAt.Equal(metaNow) {
		t.Fatalf("first = %+v", first)
	}
	later := metaNow.Add(time.Hour)
	if !UpsertRule(&doc, NewRuleMeta(metaMarker, "group2", "iptables", "api", later), later) {
		t.Fatal("second upsert refused")
	}
	if len(doc.Rules) != 1 {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	second := doc.Rules[0]
	if !second.CreatedAt.Equal(created) {
		t.Fatalf("created_at changed: %+v", second)
	}
	if second.Note != "api" || second.GroupID != "group2" ||
		!second.UpdatedAt.Equal(later) {
		t.Fatalf("second = %+v", second)
	}
	// A partial update with no note must not erase the stored note.
	if !UpsertRule(&doc, NewRuleMeta(metaMarker, "group2", "iptables", "", later), later) {
		t.Fatal("empty-note upsert refused")
	}
	if doc.Rules[0].Note != "api" {
		t.Fatalf("empty note erased metadata: %+v", doc.Rules[0])
	}
	if SetRuleStatus(&doc, metaMarker, StatusUnknown, later) {
		t.Fatal("status unknown -> unknown must not report a change")
	}
	if !SetRuleStatus(&doc, metaMarker, StatusNormal, later) {
		t.Fatal("status change not reported")
	}
	if doc.Rules[0].Status != StatusNormal || doc.Rules[0].StatusAt == nil {
		t.Fatalf("rule = %+v", doc.Rules[0])
	}
	if SetRuleStatus(&doc, metaMarker, StatusNormal, later.Add(time.Minute)) {
		t.Fatal("same status reported as a change")
	}
	if !RemoveRule(&doc, metaMarker) || RemoveRule(&doc, metaMarker) {
		t.Fatalf("remove = %+v", doc.Rules)
	}
	if len(doc.Rules) != 0 {
		t.Fatalf("rules = %+v", doc.Rules)
	}
}

func TestNormalizeNoteBounds(t *testing.T) {
	long := strings.Repeat("x", MaxRuleNoteRunes+20)
	if got := NormalizeNote(long); len([]rune(got)) != MaxRuleNoteRunes {
		t.Fatalf("note len = %d", len([]rune(got)))
	}
	if got := NormalizeNote(" a\x00b\tc "); got != "abc" {
		t.Fatalf("note = %q", got)
	}
}
