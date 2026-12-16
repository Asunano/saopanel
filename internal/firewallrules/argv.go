package firewallrules

import (
	"net"
	"strconv"
	"strings"
)

// AllowedBinary is the complete set of programs this package may start. A path,
// a shell or any other binary is refused before exec.
func AllowedBinary(name string) bool {
	switch name {
	case "ufw", "iptables", "ip6tables", "iptables-save", "ip6tables-save",
		"iptables-restore", "ip6tables-restore", "netfilter-persistent", "systemctl",
		"sysctl", "firewall-cmd", "firewall-offline-cmd", "nft":
		return true
	}
	return false
}

// AllowedPersistencePath is the fixed file set a save may write.
func AllowedPersistencePath(path string) bool {
	switch path {
	case "/etc/iptables/rules.v4", "/etc/iptables/rules.v6",
		"/etc/sysconfig/iptables", "/etc/sysconfig/ip6tables",
		"/etc/nftables.d/99-saopanel.nft":
		return true
	}
	return false
}

// ReadablePath is the fixed read-only path set, here only ip_forward.
func ReadablePath(path string) bool {
	switch path {
	case "/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding",
		"/proc/sys/net/ipv4/icmp_echo_ignore_all",
		"/proc/sys/net/ipv6/icmp_echo_ignore_all",
		"/etc/nftables.conf":
		return true
	}
	return false
}

// AllowedArgv is the write allowlist. It accepts exactly the argv shapes this
// package builds: status/version reads, marked add/delete, the two save
// binaries and one systemd read. Flush, reset, chain deletion and default
// policy changes are not representable.
func AllowedArgv(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	base := argv[0]
	if strings.ContainsAny(base, `/\`) {
		return false
	}
	switch base {
	case "ufw":
		return ufwArgvOK(argv[1:])
	case "iptables", "ip6tables":
		return iptablesArgvOK(argv[1:])
	case "iptables-save", "ip6tables-save":
		return len(argv) == 1
	case "iptables-restore", "ip6tables-restore":
		// Restore is not used in this slice: it reads a whole ruleset on stdin,
		// which is exactly the bulk write the marker model forbids.
		return false
	case "netfilter-persistent":
		return len(argv) == 2 && argv[1] == "save"
	case "systemctl":
		return systemctlArgvOK(argv[1:])
	case "sysctl":
		return len(argv) == 3 && argv[1] == "-w" && sysctlSettingOK(argv[2])
	case "firewall-cmd":
		return firewalldArgvOK(argv[1:])
	case "firewall-offline-cmd":
		return firewalldOfflineArgvOK(argv[1:])
	case "nft":
		return nftArgvOK(argv[1:])
	}
	return false
}

// systemctlArgvOK accepts the one read and the two service switches a takeover
// needs. ufw is deliberately absent: UFW is switched by its own command, not by
// starting or stopping a unit.
func systemctlArgvOK(args []string) bool {
	if len(args) == 2 && args[0] == "is-active" {
		return unitAllowed(args[1])
	}
	if len(args) == 3 && (args[0] == "enable" || args[0] == "disable") &&
		args[1] == "--now" {
		return switchUnitAllowed(args[2])
	}
	return false
}

func switchUnitAllowed(unit string) bool {
	return unit == "firewalld" || unit == "nftables"
}

// firewalldOfflineArgvOK is the read-only offline config surface: it never
// writes a zone, policy or default.
func firewalldOfflineArgvOK(args []string) bool {
	return len(args) == 1 && (args[0] == "--get-default-zone" ||
		args[0] == "--list-all-zones" || args[0] == "--list-all-policies")
}

func unitAllowed(unit string) bool {
	switch unit {
	case "ufw", "firewalld", "nftables", "netfilter-persistent", "iptables":
		return true
	}
	return false
}

func ufwArgvOK(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--version":
		return len(args) == 1
	case "status":
		if len(args) == 1 {
			return true
		}
		return len(args) == 2 && (args[1] == "numbered" || args[1] == "verbose")
	case "show":
		return len(args) == 2 && args[1] == "added"
	case "--force":
		if len(args) == 2 && args[1] == "enable" {
			return true
		}
		if len(args) != 3 || args[1] != "delete" {
			return false
		}
		n, err := strconv.Atoi(args[2])
		return err == nil && n > 0
	case "disable":
		return len(args) == 1
	case "allow", "deny":
		return ufwRuleTokensOK(args[1:])
	}
	return false
}

// ufwRuleTokensOK constrains the add grammar. There is no delete, reset,
// enable, disable, insert, default, route or out token in it.
func ufwRuleTokensOK(tokens []string) bool {
	commentSeen, fromSeen := false, false
	for i := 0; i < len(tokens); {
		switch tokens[i] {
		case "proto":
			if i+1 >= len(tokens) || !ufwProtocol(tokens[i+1]) {
				return false
			}
			i += 2
		case "from":
			if i+1 >= len(tokens) || !addressToken(tokens[i+1]) {
				return false
			}
			fromSeen = true
			i += 2
		case "to":
			if i+1 >= len(tokens) || tokens[i+1] != "any" {
				return false
			}
			i += 2
		case "port":
			if i+1 >= len(tokens) || !portToken(tokens[i+1]) {
				return false
			}
			i += 2
		case "comment":
			if i+1 >= len(tokens) || !markerComment(tokens[i+1]) {
				return false
			}
			commentSeen = true
			i += 2
		default:
			return false
		}
	}
	return commentSeen && fromSeen
}

func ufwProtocol(proto string) bool {
	switch proto {
	case "tcp", "udp", "icmp", "ipv6-icmp":
		return true
	}
	return false
}

func markerComment(comment string) bool {
	_, ok := splitMarkerComment(comment)
	return ok
}

func addressToken(raw string) bool {
	if net.ParseIP(raw) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(raw)
	return err == nil
}

func portToken(raw string) bool {
	lo, hi, isRange := strings.Cut(raw, "-")
	if _, err := strconv.Atoi(lo); err != nil {
		return false
	}
	if !isRange {
		n, _ := strconv.Atoi(lo)
		return n >= 1 && n <= 65535
	}
	if _, err := strconv.Atoi(hi); err != nil {
		return false
	}
	return true
}

func iptablesArgvOK(args []string) bool {
	if len(args) == 0 {
		return false
	}
	i, table := 0, "filter"
	if args[0] == "-t" {
		if len(args) < 3 {
			return false
		}
		table = args[1]
		if table != "nat" && table != "filter" {
			return false
		}
		i = 2
	}
	switch args[i] {
	case "-S":
		if i+1 == len(args) {
			return true
		}
		return i+2 == len(args) && chainAllowed(table, args[i+1])
	case "-I":
		if i+3 > len(args) {
			return false
		}
		if !chainAllowed(table, args[i+1]) || args[i+2] != "1" {
			return false
		}
		return iptablesSpecOK(args[i+3:], table, args[i+1])
	case "-D":
		if i+2 > len(args) || !chainAllowed(table, args[i+1]) {
			return false
		}
		return iptablesSpecOK(args[i+2:], table, args[i+1])
	}
	return false
}

// chainAllowed keeps the package out of DOCKER/DOCKER-USER and out of any
// chain it was not built to manage.
func chainAllowed(table, chain string) bool {
	if table == "nat" {
		return chain == "PREROUTING"
	}
	switch chain {
	case "INPUT", "OUTPUT", "FORWARD":
		return true
	}
	return false
}

var iptablesFlags = map[string]int{
	"-p": 1, "-m": 1, "-s": 1, "-d": 1, "-j": 1,
	"--dport": 1, "--sport": 1, "--to-destination": 1,
	"--comment": 1, "--icmp-type": 1,
}

func iptablesSpecOK(spec []string, table, chain string) bool {
	commentSeen, jumpSeen, destSeen := false, false, false
	for i := 0; i < len(spec); {
		flag := spec[i]
		argc, ok := iptablesFlags[flag]
		if !ok || i+argc >= len(spec) {
			return false
		}
		value := spec[i+1]
		switch flag {
		case "-p":
			if !ufwProtocol(value) {
				return false
			}
		case "-m":
			if !matchModule(value) {
				return false
			}
		case "-s", "-d":
			if !addressToken(value) {
				return false
			}
		case "-j":
			if value == "DNAT" {
				if table != "nat" || chain != "PREROUTING" {
					return false
				}
			} else if value != "ACCEPT" && value != "DROP" {
				return false
			}
			jumpSeen = true
		case "--dport", "--sport":
			if !portToken(value) {
				return false
			}
		case "--comment":
			if !markerComment(value) {
				return false
			}
			commentSeen = true
		case "--to-destination":
			if !destinationToken(value) {
				return false
			}
			destSeen = true
		case "--icmp-type":
			if value == "" || strings.ContainsAny(value, `/\ `) {
				return false
			}
		}
		i += argc + 1
	}
	if destSeen && !containsFlag(spec, "-j", "DNAT") {
		return false
	}
	return commentSeen && jumpSeen
}

func containsFlag(spec []string, flag, value string) bool {
	for i := 0; i+1 < len(spec); i++ {
		if spec[i] == flag && spec[i+1] == value {
			return true
		}
	}
	return false
}

func matchModule(name string) bool {
	switch name {
	case "tcp", "udp", "icmp", "ipv6-icmp", "comment":
		return true
	}
	return false
}

func destinationToken(raw string) bool {
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return false
	}
	return net.ParseIP(host) != nil && portToken(port)
}
