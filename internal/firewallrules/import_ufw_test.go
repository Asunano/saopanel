package firewallrules

import (
	"context"
	"testing"
)

func TestImportAcceptsUFUExportChainNames(t *testing.T) {
	host := newFakeHost()
	host.binaries["ufw"] = true
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:0123456789abcdef"
	doc := ImportRequest{Format: ImportFormat, Backend: "ufw", Rules: []ImportRule{{
		Marker: marker, Managed: boolPtr(true), Backend: "ufw", Family: "ipv4",
		Table: "ufw", Chain: "IN", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80", Source: "0.0.0.0/0",
	}}}
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil || !preview.Valid || preview.Summary.Create != 1 {
		t.Fatalf("preview = %+v err=%v", preview, err)
	}
	res, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil || res.Summary.Created != 1 {
		t.Fatalf("apply = %+v err=%v", res.Summary, err)
	}
	if len(host.ufw) != 1 || host.ufw[0].comment != marker {
		t.Fatalf("ufw rules = %+v", host.ufw)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestImportPreviewIsInvalidWhenAnyGroupIsInvalid(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	good := "saopanel:0000000000000001"
	bad := "saopanel:0000000000000002"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables", Rules: []ImportRule{
		importRowFor(good, "80", "0.0.0.0/0"),
		{Marker: bad, Backend: "iptables", Family: "ipv4", Table: "filter",
			Chain: "FORWARD", Direction: "in", Action: "allow", Protocol: "tcp",
			Ports: "81", Source: "0.0.0.0/0"},
	}}
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Valid || preview.Summary.Invalid != 1 || preview.Summary.Create != 1 {
		t.Fatalf("preview = %+v", preview)
	}
}
