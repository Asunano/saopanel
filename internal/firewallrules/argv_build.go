package firewallrules

// Fixed argv builders. Every token here is either a constant, a validated
// port/address, or the marker comment. No builder concatenates a shell string.

import (
	"net"
	"strconv"
)

// ufwAddArgv builds one managed ufw rule. All tokens are fixed: action,
// protocol, source, port and the marker comment.
func ufwAddArgv(t RuleTarget, comment string) []string {
	argv := []string{"ufw", t.Action}
	if t.Protocol != "all" {
		proto := t.Protocol
		if t.Family == "ipv6" && proto == "icmp" {
			proto = "ipv6-icmp"
		}
		argv = append(argv, "proto", proto)
	}
	argv = append(argv, "from", t.Source)
	if t.Port != "" {
		argv = append(argv, "to", "any", "port", t.Port)
	}
	return append(argv, "comment", comment)
}

// iptablesAddArgv builds one managed filter rule at the head of INPUT/OUTPUT.
func iptablesAddArgv(binary string, t RuleTarget, comment string) []string {
	argv := []string{binary, "-I", t.Chain, "1"}
	if t.Protocol != "all" {
		proto := iptablesProtocol(t.Protocol, t.Family)
		argv = append(argv, "-p", proto, "-m", proto)
		if t.Port != "" {
			argv = append(argv, "--dport", t.Port)
		}
	}
	if t.Direction == "in" {
		argv = append(argv, "-s", t.Source)
	} else {
		argv = append(argv, "-d", t.Source)
	}
	argv = append(argv, "-m", "comment", "--comment", comment)
	return append(argv, "-j", jumpFor(t.Action))
}

func iptablesProtocol(protocol, family string) string {
	if protocol == "icmp" && family == "ipv6" {
		return "ipv6-icmp"
	}
	return protocol
}

func jumpFor(action string) string {
	if action == "deny" {
		return "DROP"
	}
	return "ACCEPT"
}

func dnatArgv(binary string, f AddForwardRequest, comment string) []string {
	dest := net.JoinHostPort(f.DestinationIP, strconv.Itoa(f.DestinationPort))
	return []string{binary, "-t", "nat", "-I", "PREROUTING", "1",
		"-p", f.Protocol, "-m", f.Protocol, "--dport", strconv.Itoa(f.PublicPort),
		"-m", "comment", "--comment", comment, "-j", "DNAT", "--to-destination", dest}
}

func forwardAcceptArgv(binary string, f AddForwardRequest, comment string) []string {
	return []string{binary, "-I", "FORWARD", "1", "-p", f.Protocol, "-m", f.Protocol,
		"-d", f.DestinationIP, "--dport", strconv.Itoa(f.DestinationPort),
		"-m", "comment", "--comment", comment, "-j", "ACCEPT"}
}

func ufwDeleteArgv(number int) []string {
	return []string{"ufw", "--force", "delete", strconv.Itoa(number)}
}
