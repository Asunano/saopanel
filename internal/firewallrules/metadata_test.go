package firewallrules

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/firewallstate"
)

func newMetaManager(t *testing.T, host *fakeHost) (*Manager, map[string]firewallstate.RuleMeta) {
	t.Helper()
	metas := map[string]firewallstate.RuleMeta{}
	now := func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }
	mgr := New(Options{
		Host: host, Now: now,
		RecordRuleMeta: func(meta firewallstate.RuleMeta) error {
			metas[meta.Marker] = meta
			return nil
		},
		DeleteRuleMeta: func(marker string) error {
			delete(metas, marker)
			return nil
		},
	})
	return mgr, metas
}

func TestAddAndDeleteRecordPanelMetadata(t *testing.T) {
	host := newFakeHost()
	mgr, metas := newMetaManager(t, host)
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80", Note: "web",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	meta, ok := metas[res.Marker]
	if !ok {
		t.Fatalf("metadata missing for %s: %+v", res.Marker, metas)
	}
	if meta.Note != "web" || meta.Backend != "iptables" || meta.GroupID != res.ID ||
		meta.Status != firewallstate.StatusUnknown || meta.CreatedAt.IsZero() {
		t.Fatalf("meta = %+v", meta)
	}
	if _, err := mgr.DeleteRule(context.Background(), res.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(metas) != 0 {
		t.Fatalf("metadata survived delete: %+v", metas)
	}
}

func TestImportRestoresCreatedAtAndRecordsMetadata(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, metas := newMetaManager(t, host)
	created := time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)
	marker := "saopanel:0123456789abcdef"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables", Rules: []ImportRule{{
		Marker: marker, Backend: "iptables", Family: "ipv4", Table: "filter",
		Chain: "INPUT", Direction: "in", Action: "allow", Protocol: "tcp",
		Ports: "80", Source: "0.0.0.0/0", Note: "web", GroupID: "g1",
		CreatedAt: &created,
	}}}
	if _, err := mgr.ApplyImport(context.Background(), doc); err != nil {
		t.Fatalf("apply: %v", err)
	}
	meta, ok := metas[marker]
	if !ok {
		t.Fatalf("metadata missing: %+v", metas)
	}
	if !meta.CreatedAt.Equal(created) {
		t.Fatalf("created_at = %v, want %v", meta.CreatedAt, created)
	}
	if meta.GroupID != "g1" || meta.Note != "web" {
		t.Fatalf("meta = %+v", meta)
	}
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil || len(preview.Groups) != 1 || preview.Groups[0].CreatedAt == nil {
		t.Fatalf("preview = %+v err=%v", preview, err)
	}
}

func TestMetadataFailureIsAWarningNotARollback(t *testing.T) {
	host := newFakeHost()
	mgr := New(Options{
		Host: host,
		Now:  func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) },
		RecordRuleMeta: func(firewallstate.RuleMeta) error {
			return errMetaWrite
		},
	})
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err != nil {
		t.Fatalf("add failed on a metadata error: %v", err)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "元数据保存失败") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	if countMarker(host, res.Marker) != 1 {
		t.Fatal("host rule was rolled back because metadata failed")
	}
}

var errMetaWrite = &Error{CodeName: CodeStateFailed, Msg: "disk full"}

func TestImportRestoresMetadataForExistingMarker(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	host.tables["iptables|filter"] = [][]string{{"-A", "INPUT", "-p", "tcp", "-m", "tcp",
		"--dport", "80", "-m", "comment", "--comment",
		"saopanel:0123456789abcdef", "-j", "ACCEPT"}}
	mgr, metas := newMetaManager(t, host)
	created := time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)
	marker := "saopanel:0123456789abcdef"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables", Rules: []ImportRule{{
		Marker: marker, Backend: "iptables", Family: "ipv4", Table: "filter",
		Chain: "INPUT", Direction: "in", Action: "allow", Protocol: "tcp",
		Ports: "80", Source: "0.0.0.0/0", Note: "restored", GroupID: "g9",
		CreatedAt: &created,
	}}}
	res, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Summary.Skipped != 1 || res.Summary.Created != 0 {
		t.Fatalf("summary = %+v", res.Summary)
	}
	meta, ok := metas[marker]
	if !ok || meta.Note != "restored" || meta.GroupID != "g9" ||
		!meta.CreatedAt.Equal(created) {
		t.Fatalf("restored metadata = %+v", meta)
	}
}
