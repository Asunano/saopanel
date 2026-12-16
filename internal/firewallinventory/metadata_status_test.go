package firewallinventory

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/firewallstate"
)

const metadataSFixture = `-P INPUT ACCEPT
-P OUTPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 22 -m comment --comment "saopanel:0123456789abcdef web" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8080 -m comment --comment "saopanel:1111111111111111" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 9999 -m comment --comment "saopanel:2222222222222222" -j ACCEPT
-A INPUT -p icmp -m icmp --icmp-type echo-request -m comment --comment "saopanel:3333333333333333" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 443 -j ACCEPT
`

const statusSSFixture = `Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process
tcp   LISTEN 0      128    0.0.0.0:22         0.0.0.0:*          users:(("sshd",pid=1,fd=3))
tcp   LISTEN 0      128    0.0.0.0:8080       0.0.0.0:*          users:(("docker-proxy",pid=2,fd=4))
`

const statusDockerFixture = `{"Names":"web","Ports":"0.0.0.0:8080->80/tcp"}
`

var statusNow = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

func statusFixture(t *testing.T) *fakeHost {
	t.Helper()
	host := newFakeHost(t)
	host.install("iptables", "iptables-save", "ss", "docker")
	host.set([]string{"iptables", "--version"}, "iptables v1.8.7 (nf_tables)\n")
	host.set([]string{"iptables", "-S"}, metadataSFixture)
	host.set([]string{"iptables-save"}, "")
	host.set([]string{"ss", "-lntup"}, statusSSFixture)
	host.set([]string{"docker", "ps", "--no-trunc", "--format", "{{json .}}"},
		statusDockerFixture)
	return host
}

func statusMetadata() map[string]firewallstate.RuleMeta {
	created := statusNow.Add(-time.Hour)
	updated := statusNow.Add(-time.Minute)
	return map[string]firewallstate.RuleMeta{
		"saopanel:0123456789abcdef": {
			Marker: "saopanel:0123456789abcdef", GroupID: "g1", Backend: "iptables",
			Note: "web", Status: firewallstate.StatusUnused, CreatedAt: created,
			UpdatedAt: updated,
		},
		"saopanel:1111111111111111": {
			Marker: "saopanel:1111111111111111", GroupID: "g2", Backend: "iptables",
			Note: "meta-only", CreatedAt: created, UpdatedAt: updated,
			Status: firewallstate.StatusUnknown,
		},
	}
}

func newStatusManager(t *testing.T, host *fakeHost, statuses *map[string]string) *Manager {
	t.Helper()
	return New(Options{
		Host: host, Now: func() time.Time { return statusNow },
		RuleMetadata: statusMetadata,
		RecordRuleStatuses: func(observed map[string]string) error {
			if statuses != nil {
				*statuses = observed
			}
			return nil
		},
	})
}

func statusByMarker(inv Inventory) map[string]Rule {
	out := map[string]Rule{}
	for _, rule := range inv.Rules {
		if rule.Marker != "" {
			out[fullMarker(rule.Marker)] = rule
		}
	}
	return out
}

func TestInventoryMergesMetadataAndClassifiesStatus(t *testing.T) {
	host := statusFixture(t)
	var recorded map[string]string
	mgr := newStatusManager(t, host, &recorded)
	inv, err := mgr.InspectStatus(context.Background())
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if inv.Scan == nil || !inv.Scan.Available {
		t.Fatalf("scan = %+v", inv.Scan)
	}
	rules := statusByMarker(inv)
	web := rules["saopanel:0123456789abcdef"]
	if web.Note != "web" || web.GroupID != "g1" || web.CreatedAt == nil ||
		web.UpdatedAt == nil {
		t.Fatalf("merged metadata = %+v", web)
	}
	if web.Status != firewallstate.StatusNormal {
		t.Fatalf("22/tcp status = %q, want normal", web.Status)
	}
	docker := rules["saopanel:1111111111111111"]
	if docker.Note != "meta-only" || docker.Status != firewallstate.StatusDocker {
		t.Fatalf("docker rule = %+v", docker)
	}
	unused := rules["saopanel:2222222222222222"]
	if unused.Status != firewallstate.StatusUnused {
		t.Fatalf("9999 status = %q, want unused", unused.Status)
	}
	icmp := rules["saopanel:3333333333333333"]
	if icmp.Status != firewallstate.StatusUnknown {
		t.Fatalf("icmp status = %q, want unknown", icmp.Status)
	}
	if recorded["saopanel:0123456789abcdef"] != firewallstate.StatusNormal ||
		recorded["saopanel:1111111111111111"] != firewallstate.StatusDocker {
		t.Fatalf("recorded = %+v", recorded)
	}
	unmanaged := false
	for _, rule := range inv.Rules {
		if rule.Managed {
			continue
		}
		unmanaged = true
		if rule.Note != "" || rule.CreatedAt != nil || rule.UpdatedAt != nil ||
			rule.Status != "" || rule.GroupID != "" {
			t.Fatalf("unmanaged rule got fabricated metadata: %+v", rule)
		}
	}
	if !unmanaged {
		t.Fatal("fixture has no unmanaged rule")
	}
}

func TestInventoryWithoutScanKeepsPersistedStatus(t *testing.T) {
	host := statusFixture(t)
	mgr := newStatusManager(t, host, nil)
	inv, err := mgr.Inspect(context.Background())
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if inv.Scan != nil {
		t.Fatal("plain Inspect ran a port scan")
	}
	rules := statusByMarker(inv)
	if got := rules["saopanel:0123456789abcdef"].Status; got != firewallstate.StatusUnused {
		t.Fatalf("persisted status = %q", got)
	}
	for _, call := range host.callKeys() {
		if strings.HasPrefix(call, "ss ") {
			t.Fatalf("plain Inspect ran %q", call)
		}
	}
}

func TestScanReusesInventorySnapshot(t *testing.T) {
	host := statusFixture(t)
	mgr := newStatusManager(t, host, nil)
	scan, err := mgr.Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if !scan.Available || len(scan.Listeners) != 2 {
		t.Fatalf("scan = %+v", scan)
	}
	count := 0
	for _, call := range host.callKeys() {
		if call == "ss -lntup" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("ss ran %d times, want 1", count)
	}
}

func TestInventoryStatusUnknownWhenScanUnavailable(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables", "iptables-save")
	host.set([]string{"iptables", "-S"}, metadataSFixture)
	host.set([]string{"iptables-save"}, "")
	mgr := newStatusManager(t, host, nil)
	inv, err := mgr.InspectStatus(context.Background())
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if inv.Scan == nil || inv.Scan.Available {
		t.Fatalf("scan = %+v", inv.Scan)
	}
	rules := statusByMarker(inv)
	// A persisted status survives; a rule with no persisted status is unknown,
	// never guessed as unused from a failed scan.
	if got := rules["saopanel:0123456789abcdef"].Status; got != firewallstate.StatusUnused {
		t.Fatalf("persisted status = %q", got)
	}
	if got := rules["saopanel:2222222222222222"].Status; got != firewallstate.StatusUnknown {
		t.Fatalf("unknown status = %q", got)
	}
	if !strings.Contains(strings.Join(inv.Warnings, " "), "端口扫描不可用") {
		t.Fatalf("warnings = %v", inv.Warnings)
	}
}

func TestInventoryMetadataNoteFallsBackToPanelNote(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables", "iptables-save")
	host.set([]string{"iptables", "-S"}, `-P INPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 8080 -m comment --comment "saopanel:1111111111111111" -j ACCEPT
`)
	host.set([]string{"iptables-save"}, "")
	mgr := newStatusManager(t, host, nil)
	inv, err := mgr.Inspect(context.Background())
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	rule := statusByMarker(inv)["saopanel:1111111111111111"]
	if rule.Note != "meta-only" {
		t.Fatalf("note = %q, want the panel fallback", rule.Note)
	}
}

const exportForwardSaveFixture = `*filter
:INPUT ACCEPT [0:0]
:FORWARD ACCEPT [0:0]
:OUTPUT ACCEPT [0:0]
-A INPUT -p tcp -m tcp --dport 22 -m comment --comment "saopanel:0123456789abcdef web" -j ACCEPT
-A FORWARD -d 10.0.0.5/32 -p tcp -m tcp --dport 80 -m comment --comment "saopanel:0123456789abcdef" -j ACCEPT
COMMIT
*nat
:PREROUTING ACCEPT [0:0]
-A PREROUTING -p tcp -m tcp --dport 8080 -m comment --comment "saopanel:0123456789abcdef" -j DNAT --to-destination 10.0.0.5:80
COMMIT
`

func TestExportCarriesPanelMetadataAndForwardPair(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables", "iptables-save")
	host.set([]string{"iptables", "-S"}, "")
	host.set([]string{"iptables-save"}, exportForwardSaveFixture)
	mgr := newStatusManager(t, host, nil)
	doc, err := mgr.Export(context.Background(), false)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(doc.Rules) != 2 || len(doc.Forwards) != 1 {
		t.Fatalf("doc rules=%d forwards=%d", len(doc.Rules), len(doc.Forwards))
	}
	input := ExportRule{}
	for _, rule := range doc.Rules {
		if rule.Chain == "INPUT" {
			input = rule
		}
	}
	if input.Marker != "saopanel:0123456789abcdef" || input.CreatedAt == nil ||
		input.Note != "web" || input.GroupID != "g1" {
		t.Fatalf("export rule = %+v", input)
	}
	fwd := doc.Forwards[0]
	if fwd.Marker != "saopanel:0123456789abcdef" || !fwd.ForwardRule ||
		fwd.PublicPort != "8080" || fwd.CreatedAt == nil {
		t.Fatalf("export forward = %+v", fwd)
	}
}

func TestInventoryWarnsWhenPanelNoteDiffersFromComment(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables", "iptables-save")
	host.set([]string{"iptables", "-S"}, `-P INPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 22 -m comment --comment "saopanel:0123456789abcdef operator-note" -j ACCEPT
`)
	host.set([]string{"iptables-save"}, "")
	meta := statusMetadata()
	entry := meta["saopanel:0123456789abcdef"]
	entry.Note = "panel-note"
	meta["saopanel:0123456789abcdef"] = entry
	mgr := New(Options{
		Host: host, Now: func() time.Time { return statusNow },
		RuleMetadata: func() map[string]firewallstate.RuleMeta { return meta },
	})
	inv, err := mgr.Inspect(context.Background())
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	rule := statusByMarker(inv)["saopanel:0123456789abcdef"]
	if rule.Note != "operator-note" {
		t.Fatalf("note = %q, want the host comment", rule.Note)
	}
	if !strings.Contains(strings.Join(inv.Warnings, " "), "不一致") {
		t.Fatalf("warnings = %v", inv.Warnings)
	}
}
