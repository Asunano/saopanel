package firewallrules

import (
	"strings"
	"testing"
)

func TestAllowedArgv(t *testing.T) {
	ok := [][]string{
		{"ufw", "status"},
		{"ufw", "status", "numbered"},
		{"ufw", "--version"},
		{"ufw", "show", "added"},
		{"ufw", "disable"},
		{"ufw", "--force", "enable"},
		{"ufw", "allow", "proto", "tcp", "from", "0.0.0.0/0", "to", "any", "port", "80", "comment", "saopanel:0123456789abcdef"},
		{"ufw", "--force", "delete", "3"},
		{"iptables", "-S", "INPUT"},
		{"iptables", "-t", "nat", "-S", "PREROUTING"},
		{"iptables", "-I", "INPUT", "1", "-p", "tcp", "-m", "tcp", "--dport", "80",
			"-s", "0.0.0.0/0", "-m", "comment", "--comment", "saopanel:0123456789abcdef", "-j", "ACCEPT"},
		{"ip6tables", "-I", "OUTPUT", "1", "-p", "tcp", "-m", "tcp", "--dport", "80",
			"-d", "::/0", "-m", "comment", "--comment", "saopanel:0123456789abcdef", "-j", "DROP"},
		{"iptables", "-t", "nat", "-I", "PREROUTING", "1", "-p", "tcp", "-m", "tcp",
			"--dport", "8080", "-m", "comment", "--comment", "saopanel:0123456789abcdef",
			"-j", "DNAT", "--to-destination", "10.0.0.5:80"},
		{"iptables-save"},
		{"netfilter-persistent", "save"},
		{"systemctl", "is-active", "ufw"},
		{"sysctl", "-w", "net.ipv4.icmp_echo_ignore_all=1"},
		{"sysctl", "-w", "net.ipv6.icmp_echo_ignore_all=0"},
	}
	for _, argv := range ok {
		if !AllowedArgv(argv) {
			t.Errorf("AllowedArgv(%q) = false, want true", argv)
		}
	}
	for _, argv := range badAllowedArgv() {
		if AllowedArgv(argv) {
			t.Errorf("AllowedArgv(%q) = true, want false", argv)
		}
	}
}

// badAllowedArgv is the negative set: the allowlist must never grow a
// destructive verb or a shell.
func badAllowedArgv() [][]string {
	return [][]string{
		{"ufw", "reset"},
		{"ufw", "enable"},
		{"ufw", "--force", "reload"},
		{"ufw", "--force", "enable", "extra"},
		{"ufw", "reload"},
		{"ufw", "default", "deny", "incoming"},
		{"ufw", "delete", "1"},
		{"ufw", "allow", "from", "1.2.3.4"},
		{"ufw", "allow", "from", "1.2.3.4", "comment", "not-a-marker"},
		{"ufw", "allow", "out", "from", "any", "comment", "saopanel:0123456789abcdef"},
		{"iptables", "-F"},
		{"iptables", "-X", "DOCKER"},
		{"iptables", "-P", "INPUT", "DROP"},
		{"iptables", "-A", "INPUT", "-j", "ACCEPT"},
		{"iptables", "-I", "DOCKER", "1", "-j", "ACCEPT"},
		{"iptables", "-I", "INPUT", "1", "-j", "ACCEPT"},
		{"iptables", "-D", "INPUT", "-j", "ACCEPT"},
		{"iptables", "-t", "nat", "-I", "DOCKER", "1", "-j", "DNAT", "--to-destination", "10.0.0.5:80"},
		{"iptables", "-I", "INPUT", "1", "-m", "comment", "--comment", "saopanel:0123456789abcdef", "-j", "REJECT"},
		{"iptables", "-I", "INPUT", "1", "-p", "tcp", "-m", "tcp", "--dport", "80",
			"-m", "comment", "--comment", "saopanel:0123456789abcdef", "-j", "DNAT",
			"--to-destination", "10.0.0.5:80"},
		{"iptables", "-I", "FORWARD", "1", "-p", "tcp", "-m", "tcp", "--dport", "80",
			"-m", "comment", "--comment", "saopanel:0123456789abcdef", "-j", "ACCEPT",
			"--to-destination", "10.0.0.5:80"},
		{"nft", "flush", "ruleset"},
		{"sh", "-c", "iptables -F"},
		{"/usr/sbin/iptables", "-S"},
		{"iptables-restore"},
		{"systemctl", "restart", "ufw"},
		{"ufw", "show", "raw"},
		{"ufw", "show", "added", "extra"},
		{"sysctl", "-w", "net.ipv4.ip_forward=1"},
		{"sysctl", "-w", "net.ipv4.icmp_echo_ignore_all=2"},
		{"sysctl", "-a"},
		{"sysctl", "-w", "net.ipv4.icmp_echo_ignore_all=1", "extra"},
	}
}

func TestRuleExpansionBothFamilies(t *testing.T) {
	e, err := normalizeAddRule(AddRuleRequest{
		Backend: "iptables", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80,443",
	})
	if err != nil {
		t.Fatalf("normalizeAddRule: %v", err)
	}
	if len(e.targets) != 4 {
		t.Fatalf("targets = %d, want 4: %+v", len(e.targets), e.targets)
	}
	if e.targets[0].Source != "0.0.0.0/0" || e.targets[2].Source != "::/0" {
		t.Fatalf("unexpected default sources: %+v", e.targets)
	}
	if e.targets[0].Chain != "INPUT" {
		t.Fatalf("chain = %q, want INPUT", e.targets[0].Chain)
	}
}

func TestRuleExpansionExplicitSourceAndOutput(t *testing.T) {
	e, err := normalizeAddRule(AddRuleRequest{
		Backend: "iptables", Family: "ipv4", Direction: "out", Action: "deny",
		Protocol: "tcp", Ports: "8000-8010", Sources: []string{"10.0.0.0/8"},
	})
	if err != nil {
		t.Fatalf("normalizeAddRule: %v", err)
	}
	if len(e.targets) != 1 || e.targets[0].Chain != "OUTPUT" ||
		e.targets[0].Source != "10.0.0.0/8" || e.targets[0].Port != "8000-8010" {
		t.Fatalf("unexpected targets: %+v", e.targets)
	}
}

func TestRuleExpansionCap(t *testing.T) {
	ports := make([]string, 0, 65)
	for i := 1; i <= 65; i++ {
		ports = append(ports, itoa(i))
	}
	_, err := normalizeAddRule(AddRuleRequest{
		Backend: "iptables", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: strings.Join(ports, ","),
	})
	if err == nil || !strings.Contains(err.Error(), "128") {
		t.Fatalf("cap error = %v, want 128", err)
	}
}

func TestRuleValidation(t *testing.T) {
	cases := []AddRuleRequest{
		{Backend: "ufw", Family: "ipv4", Direction: "out", Action: "allow", Protocol: "tcp", Ports: "80"},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "icmp", Ports: "80"},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "0"},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "90-80"},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "80", Sources: []string{"::/0"}},
		{Backend: "ip6tables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "80"},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "80", Note: `bad"note`},
		{Backend: "iptables", Family: "ipv4", Direction: "in", Action: "allow", Protocol: "tcp", Ports: "80", Note: "has saopanel:0123456789abcdef"},
	}
	for _, req := range cases {
		if _, err := normalizeAddRule(req); err == nil {
			t.Errorf("normalizeAddRule(%+v) = nil error", req)
		}
	}
}

func TestNativeBackendExpansion(t *testing.T) {
	for _, backend := range []string{"firewalld", "nftables"} {
		e, err := normalizeAddRule(AddRuleRequest{
			Backend: backend, Family: "both", Direction: "out", Action: "deny",
			Protocol: "tcp", Ports: "80,443",
		})
		if err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
		if len(e.targets) != 4 || e.targets[0].Chain != "output" {
			t.Fatalf("%s targets = %+v", backend, e.targets)
		}
	}
	if _, err := normalizeAddRule(AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "all", Ports: "80",
	}); err == nil {
		t.Fatal("all protocol with ports must be rejected")
	}
}

func TestNoteAndMarker(t *testing.T) {
	note, err := normalizeNote("  web  ")
	if err != nil || note != "web" {
		t.Fatalf("note = %q, %v", note, err)
	}
	comment := commentFor("saopanel:0123456789abcdef", "web 入口")
	if !strings.HasPrefix(comment, "saopanel:0123456789abcdef web") {
		t.Fatalf("comment = %q", comment)
	}
	marker, ok := splitMarkerComment(comment)
	if !ok || marker != "saopanel:0123456789abcdef" {
		t.Fatalf("marker = %q, %v", marker, ok)
	}
	if _, ok := splitMarkerComment("prefix saopanel:0123456789abcdef"); ok {
		t.Fatal("marker not at start must be rejected")
	}
	if !ValidID("0123456789abcdef") || ValidID("0123456789ABCDEF") || ValidID("short") {
		t.Fatal("ValidID is wrong")
	}
}

func TestForwardValidation(t *testing.T) {
	base := AddForwardRequest{Backend: "iptables", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80}
	if _, _, _, err := normalizeForward(base); err != nil {
		t.Fatalf("valid forward rejected: %v", err)
	}
	cases := []AddForwardRequest{
		{Backend: "ufw", Protocol: "tcp", PublicPort: 8080, DestinationIP: "10.0.0.5", DestinationPort: 80},
		{Backend: "ip6tables", Protocol: "tcp", PublicPort: 8080, DestinationIP: "10.0.0.5", DestinationPort: 80},
		{Backend: "iptables", Protocol: "icmp", PublicPort: 8080, DestinationIP: "10.0.0.5", DestinationPort: 80},
		{Backend: "iptables", Protocol: "tcp", PublicPort: 0, DestinationIP: "10.0.0.5", DestinationPort: 80},
		{Backend: "iptables", Protocol: "tcp", PublicPort: 8080, DestinationIP: "not-ip", DestinationPort: 80},
	}
	for _, req := range cases {
		if _, _, _, err := normalizeForward(req); err == nil {
			t.Errorf("normalizeForward(%+v) = nil error", req)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [8]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func TestPingReadablePathsAreFixed(t *testing.T) {
	for _, path := range []string{
		"/proc/sys/net/ipv4/icmp_echo_ignore_all",
		"/proc/sys/net/ipv6/icmp_echo_ignore_all",
	} {
		if !ReadablePath(path) {
			t.Fatalf("ReadablePath(%q) = false", path)
		}
	}
	if ReadablePath("/proc/sys/net/ipv4/ip_forward_extra") ||
		ReadablePath("/etc/sysctl.conf") {
		t.Fatal("ReadablePath accepted an arbitrary path")
	}
}
