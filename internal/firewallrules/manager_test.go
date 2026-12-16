package firewallrules

import (
	"context"
	"strings"
	"testing"
)

func newTestManager(h *fakeHost) *Manager {
	return New(Options{Host: h})
}

func TestAddUFWGroupAndDelete(t *testing.T) {
	h := newFakeHost()
	m := newTestManager(h)
	res, err := m.AddRule(context.Background(), AddRuleRequest{
		Backend: "ufw", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80,443", Note: "web",
	})
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if res.Count != 4 || len(h.ufw) != 4 {
		t.Fatalf("count=%d host=%d, want 4", res.Count, len(h.ufw))
	}
	if !res.Persist.Saved || res.Persist.Tool != "ufw" {
		t.Fatalf("persist = %+v", res.Persist)
	}
	for _, rule := range h.ufw {
		if !strings.HasPrefix(rule.comment, res.Marker+" web") {
			t.Fatalf("comment = %q, want marker+note", rule.comment)
		}
	}
	del, err := m.DeleteRule(context.Background(), res.ID)
	if err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if del.Deleted != 4 || len(h.ufw) != 0 {
		t.Fatalf("deleted=%d host=%d", del.Deleted, len(h.ufw))
	}
	if _, err := m.DeleteRule(context.Background(), res.ID); err == nil {
		t.Fatal("second delete must fail not_found")
	}
}

func TestAddIPTablesBothAndDeleteLeavesUnmarked(t *testing.T) {
	h := newFakeHost()
	// An operator's own unmarked rule must survive every panel delete.
	h.tables["iptables|filter"] = [][]string{
		{"-A", "INPUT", "-p", "tcp", "--dport", "22", "-j", "ACCEPT"},
	}
	m := newTestManager(h)
	res, err := m.AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("count = %d, want 2", res.Count)
	}
	if !hasMarkedLine(h.tables["iptables|filter"], res.Marker) {
		t.Fatal("iptables INPUT lacks the marker")
	}
	if !hasMarkedLine(h.tables["ip6tables|filter"], res.Marker) {
		t.Fatal("ip6tables INPUT lacks the marker")
	}
	del, err := m.DeleteRule(context.Background(), res.ID)
	if err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if del.Deleted != 2 {
		t.Fatalf("deleted = %d, want 2", del.Deleted)
	}
	if len(h.tables["iptables|filter"]) != 1 ||
		!sameTokens(h.tables["iptables|filter"][0],
			[]string{"-A", "INPUT", "-p", "tcp", "--dport", "22", "-j", "ACCEPT"}) {
		t.Fatalf("unmarked rule changed: %+v", h.tables["iptables|filter"])
	}
	if len(h.tables["ip6tables|filter"]) != 0 {
		t.Fatalf("ip6tables not empty: %+v", h.tables["ip6tables|filter"])
	}
}

func TestAddIPTablesOutboundUsesDestination(t *testing.T) {
	h := newFakeHost()
	m := newTestManager(h)
	res, err := m.AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "out", Action: "deny",
		Protocol: "tcp", Ports: "443", Sources: []string{"203.0.113.0/24"},
	})
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	line := h.tables["iptables|filter"][0]
	if line[1] != "OUTPUT" || !containsToken(line, "-d") ||
		!containsToken(line, "203.0.113.0/24") || !containsToken(line, "DROP") {
		t.Fatalf("line = %+v", line)
	}
	if !hasMarkedLine(h.tables["iptables|filter"], res.Marker) {
		t.Fatal("marker missing")
	}
}

func TestAddForwardAndDelete(t *testing.T) {
	h := newFakeHost()
	h.ipFwd = "0"
	m := newTestManager(h)
	res, err := m.AddForward(context.Background(), AddForwardRequest{
		Backend: "iptables", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80, ForwardRule: true,
	})
	if err != nil {
		t.Fatalf("AddForward: %v", err)
	}
	if res.IPForward || res.Count != 2 {
		t.Fatalf("res = %+v", res)
	}
	if !warnContains(res.Warnings, "ip_forward=0") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	if !hasMarkedLine(h.tables["iptables|nat"], res.Marker) ||
		!hasMarkedLine(h.tables["iptables|filter"], res.Marker) {
		t.Fatal("DNAT or FORWARD rule missing")
	}
	del, err := m.DeleteForward(context.Background(), res.ID)
	if err != nil {
		t.Fatalf("DeleteForward: %v", err)
	}
	if del.Deleted != 2 || len(h.tables["iptables|nat"]) != 0 ||
		len(h.tables["iptables|filter"]) != 0 {
		t.Fatalf("delete = %+v nat=%v filter=%v", del, h.tables["iptables|nat"],
			h.tables["iptables|filter"])
	}
}

func TestPersistExplicitAndFailure(t *testing.T) {
	h := newFakeHost()
	h.binaries["netfilter-persistent"] = true
	m := newTestManager(h)
	res, err := m.Persist(context.Background(), PersistRequest{Backend: "iptables"})
	if err != nil {
		t.Fatalf("Persist: %v", err)
	}
	if !res.Persist.Saved || res.Persist.Tool != "netfilter-persistent" {
		t.Fatalf("persist = %+v", res.Persist)
	}

	fail := newFakeHost()
	fail.saveFail = true
	failRes, err := newTestManager(fail).Persist(context.Background(),
		PersistRequest{Backend: "iptables"})
	if err != nil {
		t.Fatalf("Persist: %v", err)
	}
	if failRes.Persist.Saved {
		t.Fatalf("save failure reported as success: %+v", failRes.Persist)
	}
	if len(failRes.Warnings) == 0 {
		t.Fatal("save failure must carry a warning")
	}
}

func TestAddRulePersistFailureWarns(t *testing.T) {
	h := newFakeHost()
	h.saveFail = true
	m := newTestManager(h)
	res, err := m.AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if res.Persist.Saved || !res.Persist.Attempted {
		t.Fatalf("persist = %+v", res.Persist)
	}
	if !warnContains(res.Warnings, "未持久化") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
}

func TestUFWInactiveRejected(t *testing.T) {
	h := newFakeHost()
	h.ufwOff = true
	_, err := newTestManager(h).AddRule(context.Background(), AddRuleRequest{
		Backend: "ufw", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("err = %v, want inactive rejection", err)
	}
}

func TestUnsupportedAndMissing(t *testing.T) {
	h := newFakeHost()
	m := newTestManager(h)
	if _, err := m.AddRule(context.Background(), AddRuleRequest{
		Backend: "ufw", Family: "ipv4", Direction: "out", Action: "allow",
		Protocol: "tcp", Ports: "80",
	}); err == nil {
		t.Fatal("UFW outbound must be unsupported")
	}
	if _, err := m.AddForward(context.Background(), AddForwardRequest{
		Backend: "ufw", Protocol: "tcp", PublicPort: 80, DestinationIP: "10.0.0.5",
		DestinationPort: 8080,
	}); err == nil {
		t.Fatal("UFW DNAT must be unsupported")
	}
	empty := newFakeHost()
	empty.binaries = map[string]bool{}
	if _, err := newTestManager(empty).AddRule(context.Background(), AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	}); err == nil {
		t.Fatal("missing iptables must fail")
	}
}

func hasMarkedLine(rows [][]string, marker string) bool {
	for _, row := range rows {
		if ruleHasMarker(row, marker) {
			return true
		}
	}
	return false
}

func containsToken(tokens []string, want string) bool {
	for _, token := range tokens {
		if token == want {
			return true
		}
	}
	return false
}

func warnContains(warnings []string, want string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, want) {
			return true
		}
	}
	return false
}
