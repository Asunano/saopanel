package firewallrules

import "testing"

func TestFirewalldArgvAllowlist(t *testing.T) {
	name := "s0123456789abcdef"
	allowed := [][]string{
		firewalldVersionArgv(), firewalldStateArgv(), firewalldReloadArgv(),
		firewalldCheckConfigArgv(), firewalldListPoliciesArgv(),
		firewalldListRichArgv(name, true), firewalldListRichArgv(name, false),
		firewalldInfoPolicyArgv(name),
		firewalldCreatePolicyArgv(name), firewalldDeletePolicyArgv(name),
		firewalldTargetArgv(name), firewalldPriorityArgv(name),
		firewalldDescriptionArgv(name, "saopanel:0123456789abcdef web"),
	}
	for _, zones := range [][][]string{
		firewalldZoneArgv(name, "ANY", "HOST"), firewalldZoneArgv(name, "HOST", "ANY"),
	} {
		for _, argv := range zones {
			allowed = append(allowed, argv)
		}
	}
	for _, target := range []RuleTarget{
		{Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Port: "80", Source: "0.0.0.0/0"},
		{Family: "ipv6", Direction: "out", Action: "deny", Protocol: "icmp", Source: "::/0"},
		{Family: "ipv4", Direction: "in", Action: "allow", Protocol: "all", Source: "10.0.0.0/8"},
	} {
		allowed = append(allowed, firewalldRichArgv(name, firewalldRichRule(target), false))
		allowed = append(allowed, firewalldRichArgv(name, firewalldRichRule(target), true))
	}
	for _, argv := range allowed {
		if !AllowedArgv(argv) {
			t.Fatalf("builder argv rejected: %v", argv)
		}
	}
	refused := [][]string{
		{"firewall-cmd", "--add-port=80/tcp"},
		{"firewall-cmd", "--permanent", "--zone=public", "--add-rich-rule=rule family=\"ipv4\" accept"},
		{"firewall-cmd", "--permanent", "--policy=s0123456789abcdef", "--add-rich-rule=rule family=\"ipv4\" log accept"},
		{"firewall-cmd", "--permanent", "--policy=s0123456789abcdef", "--add-rich-rule=rule family=\"ipv4\" masquerade"},
		{"firewall-cmd", "--permanent", "--policy=s0123456789abcdef", "--add-rich-rule=rule family=\"ipv4\" reject"},
		{"firewall-cmd", "--permanent", "--policy=s0123456789abcdef", "--add-rich-rule=rule family=\"ipv4\" port port=\"80\" protocol=\"tcp\" priority=\"1\" accept"},
		{"firewall-cmd", "--permanent", "--new-policy=other"},
		{"firewall-cmd", "--reload", "extra"},
		{"firewall-cmd", "/bin/sh", "-c", "id"},
	}
	for _, argv := range refused {
		if AllowedArgv(argv) {
			t.Fatalf("refused argv accepted: %v", argv)
		}
	}
}

func TestNFTArgvAllowlist(t *testing.T) {
	allowed := [][]string{
		nftVersionArgv(), nftListTableJSONArgv(), nftListTableArgv(),
		nftAddTableArgv(),
	}
	for _, chain := range []string{nftChainInput, nftChainOutput, nftChainForward, nftChainPrerouting} {
		allowed = append(allowed, nftAddChainArgv(chain))
	}
	comment := commentFor("saopanel:0123456789abcdef", "web")
	for _, target := range []RuleTarget{
		{Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Port: "80", Chain: nftChainInput},
		{Family: "ipv6", Direction: "in", Action: "deny", Protocol: "icmp", Chain: nftChainInput},
		{Family: "ipv4", Direction: "out", Action: "allow", Protocol: "all", Chain: nftChainOutput},
	} {
		allowed = append(allowed, nftAddRuleArgv(target, comment))
	}
	norm := AddForwardRequest{Family: "ipv4", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80, ForwardRule: true}
	allowed = append(allowed, nftAddForwardArgv(norm, comment), nftForwardAcceptArgv(norm, comment))
	allowed = append(allowed, nftDeleteRuleArgv(nftChainInput, 7))
	for _, argv := range allowed {
		if !AllowedArgv(argv) {
			t.Fatalf("builder argv rejected: %v", argv)
		}
	}
	refused := [][]string{
		{"nft", "flush", "ruleset"},
		{"nft", "delete", "table", "inet", "saopanel"},
		{"nft", "delete", "chain", "inet", "saopanel", "input"},
		{"nft", "add", "rule", "inet", "saopanel", "input", "accept"},
		{"nft", "add", "rule", "inet", "saopanel", "input", "comment", "\"x\"", "accept"},
		{"nft", "add", "rule", "inet", "saopanel", "input", "comment", "\"saopanel:0123456789abcdef\"", "masquerade"},
		{"nft", "add", "rule", "ip", "filter", "input", "tcp", "dport", "80", "accept"},
		{"nft", "add", "chain", "inet", "saopanel", "input", "{ type filter hook input priority 100 ; policy drop ; }"},
		{"nft", "list", "table", "ip", "filter"},
	}
	for _, argv := range refused {
		if AllowedArgv(argv) {
			t.Fatalf("refused argv accepted: %v", argv)
		}
	}
}
