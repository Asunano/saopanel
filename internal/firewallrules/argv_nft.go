package firewallrules

// nftables writes live in one dedicated table, "inet saopanel". The table owns
// only its own input/output/forward/prerouting chains; no other table is read,
// flushed or deleted, and no chain policy is ever changed from accept.

import (
	"net"
	"strconv"
)

const (
	nftFamily = "inet"
	nftTable  = "saopanel"

	nftChainInput      = "input"
	nftChainOutput     = "output"
	nftChainForward    = "forward"
	nftChainPrerouting = "prerouting"
)

var nftChainSpecs = map[string]string{
	nftChainInput:      "{ type filter hook input priority 0 ; policy accept ; }",
	nftChainOutput:     "{ type filter hook output priority 0 ; policy accept ; }",
	nftChainForward:    "{ type filter hook forward priority 0 ; policy accept ; }",
	nftChainPrerouting: "{ type nat hook prerouting priority dstnat ; policy accept ; }",
}

func nftRuleChain(direction string) string {
	if direction == "out" {
		return nftChainOutput
	}
	return nftChainInput
}

func nftListTableJSONArgv() []string {
	return []string{"nft", "-j", "list", "table", nftFamily, nftTable}
}

func nftListTableArgv() []string {
	return []string{"nft", "list", "table", nftFamily, nftTable}
}

func nftAddTableArgv() []string {
	return []string{"nft", "add", "table", nftFamily, nftTable}
}

func nftAddChainArgv(chain string) []string {
	return []string{"nft", "add", "chain", nftFamily, nftTable, chain, nftChainSpecs[chain]}
}

func nftDeleteRuleArgv(chain string, handle int) []string {
	return []string{"nft", "delete", "rule", nftFamily, nftTable, chain,
		"handle", strconv.Itoa(handle)}
}

func nftVersionArgv() []string { return []string{"nft", "--version"} }

// nftCommentToken quotes the marker comment into one argv token. nft's CLI
// joins argv with spaces before parsing, so the quotes are part of the token;
// they are not shell quotes.
func nftCommentToken(comment string) string { return `"` + comment + `"` }

// nftAddRuleArgv builds one managed filter rule. The family match is explicit
// so a family=both request stays two distinct rules.
func nftAddRuleArgv(t RuleTarget, comment string) []string {
	argv := []string{"nft", "insert", "rule", nftFamily, nftTable, t.Chain}
	argv = append(argv, nftFamilyClause(t.Family, t.Direction)...)
	argv = append(argv, nftProtocolClause(t.Protocol, t.Family, t.Port)...)
	argv = append(argv, nftVerdict(t.Action), "comment", nftCommentToken(comment))
	return argv
}

func nftFamilyClause(family, direction string) []string {
	verb := "saddr"
	if direction == "out" {
		verb = "daddr"
	}
	if family == "ipv6" {
		return []string{"ip6", verb, "::/0"}
	}
	return []string{"ip", verb, "0.0.0.0/0"}
}

func nftProtocolClause(protocol, family, port string) []string {
	switch protocol {
	case "tcp", "udp":
		return []string{protocol, "dport", port}
	case "icmp":
		return []string{"meta", "l4proto", icmpProtocol(protocol, family)}
	}
	return nil
}

func nftVerdict(action string) string {
	if action == "deny" {
		return "drop"
	}
	return "accept"
}

// nftAddForwardArgv builds the DNAT rule in the dedicated nat chain.
func nftAddForwardArgv(f AddForwardRequest, comment string) []string {
	argv := []string{"nft", "insert", "rule", nftFamily, nftTable, nftChainPrerouting}
	argv = append(argv, nftNfprotoClause(f.Family)...)
	argv = append(argv, f.Protocol, "dport", strconv.Itoa(f.PublicPort))
	argv = append(argv, "dnat", nftDNATFamily(f.Family), "to",
		net.JoinHostPort(f.DestinationIP, strconv.Itoa(f.DestinationPort)))
	return append(argv, "comment", nftCommentToken(comment))
}

// nftForwardAcceptArgv builds the optional FORWARD accept. The dedicated
// forward chain has policy accept; this rule only overrides an existing DROP in
// another table when the operator asked for the companion rule.
func nftForwardAcceptArgv(f AddForwardRequest, comment string) []string {
	argv := []string{"nft", "insert", "rule", nftFamily, nftTable, nftChainForward}
	argv = append(argv, nftNfprotoClause(f.Family)...)
	argv = append(argv, nftForwardDestClause(f)...)
	argv = append(argv, f.Protocol, "dport", strconv.Itoa(f.DestinationPort))
	argv = append(argv, "accept", "comment", nftCommentToken(comment))
	return argv
}

func nftNfprotoClause(family string) []string {
	if family == "ipv6" {
		return []string{"meta", "nfproto", "ip6"}
	}
	return []string{"meta", "nfproto", "ipv4"}
}

func nftForwardDestClause(f AddForwardRequest) []string {
	if f.Family == "ipv6" {
		return []string{"ip6", "daddr", f.DestinationIP}
	}
	return []string{"ip", "daddr", f.DestinationIP}
}

func nftDNATFamily(family string) string {
	if family == "ipv6" {
		return "ip6"
	}
	return "ip"
}

// nftArgvOK accepts exactly the fixed command set this package builds.
func nftArgvOK(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--version":
		return len(args) == 1
	case "-j":
		return equalTokens(args, "-j", "list", "table", nftFamily, nftTable) ||
			equalTokens(args, "-j", "list", "ruleset")
	case "list":
		return equalTokens(args, "list", "table", nftFamily, nftTable) ||
			equalTokens(args, "list", "ruleset")
	case "add":
		return nftAddArgvOK(args)
	case "insert":
		if len(args) < 5 || args[1] != "rule" || args[2] != nftFamily || args[3] != nftTable {
			return false
		}
		return nftRuleArgvOK(args[4], args[5:])
	case "delete":
		return nftDeleteArgvOK(args)
	}
	return false
}

func nftAddArgvOK(args []string) bool {
	if len(args) < 3 {
		return false
	}
	if args[1] == "table" {
		return equalTokens(args, "add", "table", nftFamily, nftTable)
	}
	if args[1] == "chain" {
		if len(args) != 6 || args[2] != nftFamily || args[3] != nftTable {
			return false
		}
		spec, ok := nftChainSpecs[args[4]]
		return ok && args[5] == spec
	}
	if args[1] == "rule" {
		if len(args) < 8 || args[2] != nftFamily || args[3] != nftTable {
			return false
		}
		return nftRuleArgvOK(args[4], args[5:])
	}
	return false
}

func nftDeleteArgvOK(args []string) bool {
	if len(args) != 7 || args[1] != "rule" || args[2] != nftFamily ||
		args[3] != nftTable || args[5] != "handle" {
		return false
	}
	if !nftChainAllowed(args[4]) {
		return false
	}
	handle, err := strconv.Atoi(args[6])
	return err == nil && handle > 0
}

func nftChainAllowed(chain string) bool {
	switch chain {
	case nftChainInput, nftChainOutput, nftChainForward, nftChainPrerouting:
		return true
	}
	return false
}

func equalTokens(argv []string, want ...string) bool {
	if len(argv) != len(want) {
		return false
	}
	for i := range want {
		if argv[i] != want[i] {
			return false
		}
	}
	return true
}

// nftRuleArgvOK parses the clauses nftAddRuleArgv, nftAddForwardArgv and
// nftForwardAcceptArgv emit: optional nfproto, optional saddr/daddr, optional
// protocol, a quoted marker comment, then a verdict or a dnat target.
func nftRuleArgvOK(chain string, tokens []string) bool {
	if !nftChainAllowed(chain) {
		return false
	}
	i := 0
	if i < len(tokens) && tokens[i] == "meta" {
		if i+2 >= len(tokens) || tokens[i+1] != "nfproto" || !nftNfproto(tokens[i+2]) {
			return false
		}
		i += 3
	}
	if i < len(tokens) && (tokens[i] == "ip" || tokens[i] == "ip6") {
		if i+2 >= len(tokens) || !nftAddrVerb(tokens[i+1]) || !nftAddrValue(tokens[i], tokens[i+2]) {
			return false
		}
		i += 3
	}
	i = nftRuleProtocol(tokens, i)
	if chain == nftChainPrerouting {
		return nftDNATOK(tokens[i:])
	}
	if i+3 != len(tokens) || (tokens[i] != "accept" && tokens[i] != "drop") ||
		tokens[i+1] != "comment" || !nftCommentOK(tokens[i+2]) {
		return false
	}
	return true
}

func nftRuleProtocol(tokens []string, i int) int {
	if i+2 < len(tokens) && (tokens[i] == "tcp" || tokens[i] == "udp") &&
		tokens[i+1] == "dport" && portToken(tokens[i+2]) {
		return i + 3
	}
	if i+2 < len(tokens) && tokens[i] == "meta" && tokens[i+1] == "l4proto" &&
		(tokens[i+2] == "icmp" || tokens[i+2] == "ipv6-icmp") {
		return i + 3
	}
	return i
}

func nftDNATOK(tokens []string) bool {
	if len(tokens) != 6 || tokens[0] != "dnat" || tokens[2] != "to" {
		return false
	}
	family := tokens[1]
	if family != "ip" && family != "ip6" {
		return false
	}
	host, port, err := net.SplitHostPort(tokens[3])
	if err != nil || net.ParseIP(host) == nil {
		return false
	}
	if _, err := strconv.Atoi(port); err != nil {
		return false
	}
	isV4 := net.ParseIP(host).To4() != nil
	return isV4 == (family == "ip") && tokens[4] == "comment" && nftCommentOK(tokens[5])
}

func nftNfproto(value string) bool { return value == "ipv4" || value == "ip6" }

func nftAddrVerb(value string) bool { return value == "saddr" || value == "daddr" }

func nftAddrValue(family, value string) bool {
	ip, _, err := net.ParseCIDR(value)
	if err != nil {
		ip = net.ParseIP(value)
		if ip == nil {
			return false
		}
	}
	return (ip.To4() != nil) == (family == "ip")
}

func nftCommentOK(token string) bool {
	if len(token) < 3 || token[0] != '"' || token[len(token)-1] != '"' {
		return false
	}
	_, ok := splitMarkerComment(token[1 : len(token)-1])
	return ok
}
