package firewallinventory

import (
	"fmt"
	"strings"
)

// parseNFTText is the fallback for a host whose nft lacks JSON output. It
// understands the `nft list ruleset -a` block format and keeps the same
// managed-table heuristic as the JSON parser.
func parseNFTText(output string) nftParse {
	var out nftParse
	family, table, chain, hook := "", "", "", ""
	depth := 0
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "table ") && strings.HasSuffix(trimmed, "{"):
			parts := strings.Fields(strings.TrimSuffix(trimmed, "{"))
			if len(parts) >= 3 {
				family, table, chain, hook = parts[1], parts[2], "", ""
				depth = 1
				if managedNFTTable(nftTable{Family: family, Name: table}) {
					out.managedTable = true
				}
			}
			continue
		case strings.HasPrefix(trimmed, "chain ") && strings.HasSuffix(trimmed, "{"):
			parts := strings.Fields(strings.TrimSuffix(trimmed, "{"))
			if len(parts) >= 2 {
				chain, hook = parts[1], ""
				depth = 2
			}
			continue
		case trimmed == "}":
			if depth == 2 {
				chain, hook = "", ""
			}
			if depth > 0 {
				depth--
			}
			continue
		case strings.HasPrefix(trimmed, "type ") && chain != "":
			hook = nftTextHook(trimmed)
			if policy := nftTextPolicy(trimmed); policy != "" {
				out.defaults = append(out.defaults, Default{
					Backend: "nftables", Family: family, Table: table,
					Chain: chain, Policy: policy,
				})
			}
			continue
		}
		if chain == "" || !looksLikeNFTRule(trimmed) {
			continue
		}
		rule, fwd := parseNFTTextLine(trimmed, family, table, chain, hook)
		out.rules = append(out.rules, rule)
		if fwd != nil {
			out.forwards = append(out.forwards, *fwd)
		}
	}
	return out
}

func nftTextHook(line string) string {
	if i := strings.Index(line, "hook "); i >= 0 {
		rest := strings.Fields(line[i+5:])
		if len(rest) > 0 {
			return strings.Trim(rest[0], ";")
		}
	}
	return ""
}

func nftTextPolicy(line string) string {
	if i := strings.Index(line, "policy "); i >= 0 {
		rest := strings.Fields(line[i+7:])
		if len(rest) > 0 {
			return strings.ToLower(strings.Trim(rest[0], ";"))
		}
	}
	return ""
}

func looksLikeNFTRule(line string) bool {
	return !strings.HasPrefix(line, "type ") && !strings.HasPrefix(line, "comment ")
}

func applyNFTTextTokens(rule *Rule, fields []string) *Forward {
	var dnat *Forward
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "tcp", "udp", "sctp", "dccp":
			rule.Protocol = fields[i]
		case "saddr", "daddr":
			if i+1 < len(fields) {
				setNFTTextAddr(rule, fields[i], strings.Trim(fields[i+1], ","))
				i++
			}
		case "dport", "sport":
			if i+1 < len(fields) {
				rule.Ports = normalizePorts(strings.Trim(fields[i+1], ","))
				i++
			}
		case "dnat":
			if i+2 < len(fields) && fields[i+1] == "to" {
				host, port := splitHostPort(strings.Trim(fields[i+2], ","))
				dnat = &Forward{DestinationIP: host, DestinationPort: port}
				i += 2
			}
		case "accept", "drop", "reject":
			rule.Action = nftAction(fields[i])
		case "jump", "goto":
			if i+1 < len(fields) {
				rule.Action = fields[i] + ":" + fields[i+1]
				i++
			}
		}
	}
	return dnat
}

func setNFTTextAddr(rule *Rule, direction, addr string) {
	if direction == "saddr" {
		rule.Source = addr
		return
	}
	rule.Destination = addr
}

func parseNFTTextLine(line, family, table, chain, hook string) (Rule, *Forward) {
	line = strings.TrimSpace(line)
	handle := ""
	if i := strings.Index(line, "# handle "); i >= 0 {
		handle = strings.TrimSpace(line[i+9:])
		line = strings.TrimSpace(line[:i])
	}
	ref := fmt.Sprintf("nft:%s:%s:%s:%s", family, table, chain, handle)
	rule := Rule{
		Ref: ref, Backend: "nftables", Family: family, Table: table, Chain: chain,
		Direction: nftDirection(nftChain{Hook: hook}, chain),
		Action:    "unknown", Protocol: "all", Source: "any", Destination: "any",
		Raw: line,
	}
	dnat := applyNFTTextTokens(&rule, strings.Fields(line))
	if rule.Ports == "" {
		rule.Ports = "any"
	}
	if dnat != nil {
		dnat.Ref, dnat.Backend, dnat.Family = ref, "nftables", family
		dnat.Table, dnat.Chain, dnat.Protocol = table, chain, rule.Protocol
		dnat.PublicPort, dnat.Source = rule.Ports, rule.Source
		dnat.Raw = line
	}
	return rule, dnat
}
