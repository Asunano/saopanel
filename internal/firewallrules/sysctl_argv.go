package firewallrules

// The fixed sysctl write grammar of the ping toggle. Only the two ICMP keys and
// only the values 0 or 1 are representable; no other key, file or flag exists.

func sysctlSettingOK(setting string) bool {
	switch setting {
	case "net.ipv4.icmp_echo_ignore_all=0", "net.ipv4.icmp_echo_ignore_all=1",
		"net.ipv6.icmp_echo_ignore_all=0", "net.ipv6.icmp_echo_ignore_all=1":
		return true
	}
	return false
}
