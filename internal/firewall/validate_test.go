package firewall

import (
	"testing"

	"saopanel/pkg/protocol"
)

const testRuleID = "0123456789abcdef"
const testChangeID = "fedcba9876543210"

func TestNormalizeRuleAcceptsClosedShape(t *testing.T) {
	cases := []struct {
		source string
		want   string
	}{
		{"any", "any"},
		{"192.0.2.10", "192.0.2.10"},
		{"2001:db8::1", "2001:db8::1"},
		{"10.1.2.3/8", "10.0.0.0/8"},
		{"2001:db8::/32", "2001:db8::/32"},
	}
	for _, tc := range cases {
		got, err := NormalizeRule(protocol.FirewallRule{
			ID: testRuleID, Action: "ALLOW", Proto: "TCP", Port: 443, Source: tc.source,
		}, true)
		if err != nil {
			t.Fatalf("%s: %v", tc.source, err)
		}
		if got.Action != "allow" || got.Proto != "tcp" || got.Source != tc.want {
			t.Fatalf("%s -> %+v", tc.source, got)
		}
	}
}

func TestNormalizeRuleRejectsUnsafeInput(t *testing.T) {
	cases := []protocol.FirewallRule{
		{ID: testRuleID, Action: "run", Proto: "tcp", Port: 22, Source: "any"},
		{ID: testRuleID, Action: "allow", Proto: "icmp", Port: 22, Source: "any"},
		{ID: testRuleID, Action: "allow", Proto: "tcp", Port: 0, Source: "any"},
		{ID: testRuleID, Action: "allow", Proto: "tcp", Port: 65536, Source: "any"},
		{ID: testRuleID, Action: "allow", Proto: "tcp", Port: 22, Source: "any;reboot"},
		{ID: testRuleID, Action: "allow", Proto: "tcp", Port: 22, Source: "example.com"},
		{ID: "0123456789ABCDEF", Action: "allow", Proto: "tcp", Port: 22, Source: "any"},
		{ID: "0123456789abcde", Action: "allow", Proto: "tcp", Port: 22, Source: "any"},
		{ID: testRuleID + "00", Action: "allow", Proto: "tcp", Port: 22, Source: "any"},
		{ID: testRuleID, Action: "allow", Proto: "tcp", Port: 22, Source: "any"},
	}
	cases[len(cases)-1].ID = ""
	for _, in := range cases {
		if _, err := NormalizeRule(in, true); errorCode(err) != protocol.CodeFirewallRuleInvalid {
			t.Fatalf("%+v accepted: %v", in, err)
		}
	}
}

func TestNormalizeGuardPorts(t *testing.T) {
	got, err := NormalizeGuardPorts([]int{22, 443, 22, 8080})
	if err != nil || len(got) != 3 || got[0] != 22 || got[1] != 443 || got[2] != 8080 {
		t.Fatalf("got %v err %v", got, err)
	}
	for _, ports := range [][]int{{0}, {65536}, {1, 2, 3, 4, 5, 6, 7, 8, 9}} {
		if _, err := NormalizeGuardPorts(ports); errorCode(err) != protocol.CodeFirewallRuleInvalid {
			t.Fatalf("%v accepted: %v", ports, err)
		}
	}
	if _, err := validateGuardPorts(nil); errorCode(err) != protocol.CodeFirewallRuleInvalid {
		t.Fatalf("empty guard ports accepted: %v", err)
	}
}

func TestNewIDShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		id, err := NewID()
		if err != nil || !ValidID(id) {
			t.Fatalf("id=%q err=%v", id, err)
		}
		if seen[id] {
			t.Fatalf("duplicate id %s", id)
		}
		seen[id] = true
	}
}
