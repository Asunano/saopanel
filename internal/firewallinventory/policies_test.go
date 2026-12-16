package firewallinventory

import "testing"

// A managed firewalld policy is invisible to zone parsing; this pins the policy
// reader that P13 takeover uses to migrate its rich rules.
func TestParseFirewalldPolicies(t *testing.T) {
	text := `s0123456789abcdef
  target: CONTINUE
  ingress-zones: ANY
  egress-zones: HOST
  description: saopanel:0123456789abcdef web
  ports:
  services:
  rich rules:
    rule family="ipv4" port port="22" protocol="tcp" accept
    rule family="ipv4" source address="10.0.0.0/8" port port="443" protocol="tcp" drop
other-policy
  target: ACCEPT
  ingress-zones: HOST
  egress-zones: ANY
  rich rules:
`
	rules := parseFirewalldPolicies(text)
	if len(rules) != 2 {
		t.Fatalf("rules = %+v", rules)
	}
	first := rules[0]
	if first.Marker != "saopanel:0123456789abcdef" || !first.Managed ||
		first.Direction != "in" || first.Action != "allow" || first.Ports != "22" {
		t.Fatalf("first = %+v", first)
	}
	second := rules[1]
	if second.Action != "deny" || second.Source != "10.0.0.0/8" ||
		second.Ports != "443" {
		t.Fatalf("second = %+v", second)
	}
}
