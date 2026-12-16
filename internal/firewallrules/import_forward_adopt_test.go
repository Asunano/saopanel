package firewallrules

import (
	"context"
	"strings"
	"testing"
)

func boolPointer(value bool) *bool { return &value }

func forwardDoc(marker string, forward ImportForward, rows ...ImportRule) ImportRequest {
	return ImportRequest{Format: ImportFormat, Backend: forward.Backend,
		Forwards: []ImportForward{forward}, Rules: rows}
}

func iptablesForward(marker string) ImportForward {
	return ImportForward{
		Marker: marker, Backend: "iptables", Family: "ipv4", Protocol: "tcp",
		PublicPort: "8080", DestinationIP: "10.0.0.5", DestinationPort: "80",
		ForwardRule: boolPointer(true),
	}
}

func TestImportDNATForwardIPTables(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:0000000000000011"
	doc := forwardDoc(marker, iptablesForward(marker))
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !preview.Valid || preview.Summary.Forwards != 1 || preview.Summary.Create != 1 ||
		len(preview.Groups) != 1 || preview.Groups[0].Kind != "forward" {
		t.Fatalf("preview = %+v", preview)
	}
	res, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Summary.Created != 1 || res.Summary.Forwards != 1 {
		t.Fatalf("summary = %+v", res.Summary)
	}
	nat := host.renderChain("iptables|nat", "PREROUTING")
	if !strings.Contains(nat, marker) || !strings.Contains(nat, "--to-destination 10.0.0.5:80") {
		t.Fatalf("PREROUTING = %q", nat)
	}
	forward := host.renderChain("iptables|filter", "FORWARD")
	if !strings.Contains(forward, marker) || !strings.Contains(forward, "ACCEPT") {
		t.Fatalf("FORWARD = %q", forward)
	}
	again, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil || again.Summary.Skipped != 1 || again.Summary.Created != 0 {
		t.Fatalf("second apply = %+v err=%v", again.Summary, err)
	}
}

func TestImportDNATForwardNFTables(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:0000000000000012"
	doc := forwardDoc(marker, ImportForward{
		Marker: marker, Backend: "nftables", Family: "ipv4", Protocol: "tcp",
		PublicPort: "8080", DestinationIP: "10.0.0.5", DestinationPort: "80",
	})
	if _, err := mgr.ApplyImport(context.Background(), doc); err != nil {
		t.Fatalf("apply: %v", err)
	}
	found := false
	for _, rule := range host.nft.rules {
		if rule.chain == nftChainPrerouting && strings.Contains(rule.comment, marker) {
			found = true
		}
	}
	if !found {
		t.Fatalf("nft rules = %+v", host.nft.rules)
	}
}

func TestImportForwardUnsupportedBackends(t *testing.T) {
	for _, backend := range []string{"firewalld", "ufw"} {
		host := nativeHost()
		mgr, _ := newOpsManager(t, host)
		marker := "saopanel:0000000000000013"
		doc := forwardDoc(marker, ImportForward{
			Marker: marker, Backend: backend, Family: "ipv4", Protocol: "tcp",
			PublicPort: "8080", DestinationIP: "10.0.0.5", DestinationPort: "80",
		})
		preview, err := mgr.PreviewImport(context.Background(), doc)
		if err != nil {
			t.Fatalf("%s preview: %v", backend, err)
		}
		if preview.Valid || preview.Summary.Unsupported != 1 || len(preview.Skipped) != 1 ||
			!strings.Contains(preview.Skipped[0].Reason, "不支持 DNAT") {
			t.Fatalf("%s preview = %+v", backend, preview)
		}
	}
}

func TestImportForwardCompanionRuleIsNotInvalid(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:0000000000000014"
	companion := ImportRule{Marker: marker, Backend: "iptables", Family: "ipv4",
		Table: "filter", Chain: "FORWARD", Direction: "forward", Action: "allow",
		Protocol: "tcp", Ports: "80", Destination: "10.0.0.5", Managed: boolPointer(true)}
	doc := forwardDoc(marker, iptablesForward(marker), companion)
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !preview.Valid || preview.Summary.Companion != 1 || preview.Summary.Invalid != 0 {
		t.Fatalf("preview = %+v", preview)
	}
	if _, err := mgr.ApplyImport(context.Background(), doc); err != nil {
		t.Fatalf("apply: %v", err)
	}
}

func TestImportRollsBackRuleWhenForwardFails(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	host.addFailAfter = 2 // rule insert succeeds, DNAT insert fails
	mgr, _ := newOpsManager(t, host)
	ruleMarker := "saopanel:0000000000000015"
	fwdMarker := "saopanel:0000000000000016"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables",
		Rules:    []ImportRule{importRowFor(ruleMarker, "80", "0.0.0.0/0")},
		Forwards: []ImportForward{iptablesForward(fwdMarker)}}
	_, err := mgr.ApplyImport(context.Background(), doc)
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if countMarker(host, ruleMarker) != 0 || countMarker(host, fwdMarker) != 0 {
		t.Fatalf("markers survived rollback: %q", host.renderChain("iptables|filter", "INPUT"))
	}
}

func TestAdoptUnmanagedRuleReplacesNative(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	seedUnmanagedRule(host, "-p", "tcp", "-m", "tcp", "--dport", "80", "-j", "ACCEPT")
	mgr, metas := newMetaManager(t, host)
	doc := adoptDoc("iptables:filter:INPUT:1", "80")
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !preview.Valid || preview.Summary.Adopt != 1 || len(preview.Adoptions) != 1 ||
		!preview.Adoptions[0].Adoptable {
		t.Fatalf("preview = %+v", preview)
	}
	if len(host.runs) != 0 {
		t.Fatalf("dry-run ran commands: %v", host.runs)
	}
	res, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Summary.Adopted != 1 {
		t.Fatalf("summary = %+v", res.Summary)
	}
	lines := host.renderChain("iptables|filter", "INPUT")
	if strings.Count(lines, "-A INPUT") != 1 || !strings.Contains(lines, "saopanel:") ||
		!strings.Contains(lines, "--dport 80") {
		t.Fatalf("INPUT = %q", lines)
	}
	if len(metas) != 1 {
		t.Fatalf("adoption metadata = %+v", metas)
	}
}

func TestAdoptionRollbackRestoresNativeRule(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	seedUnmanagedRule(host, "-p", "tcp", "-m", "tcp", "--dport", "80", "-j", "ACCEPT")
	seedUnmanagedRule(host, "-p", "tcp", "-m", "tcp", "--dport", "81", "-j", "ACCEPT")
	host.addFailAfter = 2 // first adopt inserts, second adopt insert fails
	mgr, _ := newOpsManager(t, host)
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables",
		AdoptUnmanaged: true, IncludeAll: true,
		Rules: []ImportRule{
			adoptRow("iptables:filter:INPUT:1", "80"),
			adoptRow("iptables:filter:INPUT:2", "81"),
		}}
	_, err := mgr.ApplyImport(context.Background(), doc)
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	lines := host.renderChain("iptables|filter", "INPUT")
	if strings.Contains(lines, "saopanel:") {
		t.Fatalf("adopted marker survived rollback: %q", lines)
	}
	if strings.Count(lines, "-A INPUT") != 2 {
		t.Fatalf("native rules were not restored: %q", lines)
	}
}

func TestAdoptionMissingNativeFailsBeforeAnyWrite(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	doc := adoptDoc("iptables:filter:INPUT:1", "80")
	_, err := mgr.ApplyImport(context.Background(), doc)
	if codeOf(err) != CodeApplyFailed || !strings.Contains(err.Error(), "找不到") {
		t.Fatalf("err = %v", err)
	}
	for _, run := range host.runs {
		if strings.Contains(run, " -I ") || strings.Contains(run, " -D ") {
			t.Fatalf("missing-native adoption wrote: %q", run)
		}
	}
}

func TestAdoptionUnsupportedRowListsReason(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	row := ImportRule{Backend: "iptables", Family: "ipv4", Table: "filter",
		Chain: "FORWARD", Direction: "forward", Action: "allow", Protocol: "tcp",
		Ports: "80", Managed: boolPointer(false)}
	preview, err := mgr.PreviewImport(context.Background(), ImportRequest{
		Format: ImportFormat, Backend: "iptables", IncludeAll: true,
		AdoptUnmanaged: true, Rules: []ImportRule{row},
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.Summary.Adopt != 0 || len(preview.Skipped) != 1 ||
		!strings.Contains(preview.Skipped[0].Reason, "不能接管") {
		t.Fatalf("preview = %+v", preview)
	}
}

func seedUnmanagedRule(host *fakeHost, spec ...string) {
	line := append([]string{"-A", "INPUT"}, spec...)
	host.tables["iptables|filter"] = append(host.tables["iptables|filter"], line)
}

func adoptRow(ref, port string) ImportRule {
	return ImportRule{Ref: ref, Backend: "iptables", Family: "ipv4",
		Table: "filter", Chain: "INPUT", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: port, Source: "any", Managed: boolPointer(false)}
}

func adoptDoc(ref, port string) ImportRequest {
	return ImportRequest{Format: ImportFormat, Backend: "iptables",
		AdoptUnmanaged: true, IncludeAll: true,
		Rules: []ImportRule{adoptRow(ref, port)}}
}

func TestImportRollsBackEarlierForwardWhenLaterFails(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	first := "saopanel:0000000000000017"
	second := "saopanel:0000000000000018"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables",
		Forwards: []ImportForward{iptablesForward(first), iptablesForward(second)}}
	// The DNAT group with forward_rule writes two rules; fail the third insert
	// so the second group is the one that breaks.
	host.addFailAfter = 3
	_, err := mgr.ApplyImport(context.Background(), doc)
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if countMarker(host, first) != 0 {
		t.Fatalf("first forward survived rollback: %q", host.renderChain("iptables|nat", "PREROUTING"))
	}
}

func TestAdoptOutboundRuleUsesDestination(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	host.tables["iptables|filter"] = [][]string{{"-A", "OUTPUT", "-p", "tcp", "-m", "tcp",
		"-d", "10.0.0.0/8", "--dport", "443", "-j", "ACCEPT"}}
	mgr, _ := newOpsManager(t, host)
	row := ImportRule{Ref: "iptables:filter:OUTPUT:1", Backend: "iptables",
		Family: "ipv4", Table: "filter", Chain: "OUTPUT", Direction: "out",
		Action: "allow", Protocol: "tcp", Ports: "443", Source: "10.0.0.0/8",
		Managed: boolPointer(false)}
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables",
		AdoptUnmanaged: true, IncludeAll: true, Rules: []ImportRule{row}}
	if _, err := mgr.ApplyImport(context.Background(), doc); err != nil {
		t.Fatalf("apply: %v", err)
	}
	lines := host.renderChain("iptables|filter", "OUTPUT")
	if strings.Count(lines, "-A OUTPUT") != 1 || !strings.Contains(lines, "-d 10.0.0.0/8") {
		t.Fatalf("OUTPUT = %q", lines)
	}
}
