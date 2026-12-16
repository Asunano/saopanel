package firewallinventory

// /proc/net fallback for the port scan. It decodes the kernel's little-endian
// hex address format; it never maps an inode to a process (that would need a
// /proc/*/fd walk and belongs in a later, separately bounded read).

import (
	"net"
	"strconv"
	"strings"
)

var procScanFiles = []struct {
	path     string
	protocol string
	family   string
}{
	{"/proc/net/tcp", "tcp", "ipv4"},
	{"/proc/net/tcp6", "tcp", "ipv6"},
	{"/proc/net/udp", "udp", "ipv4"},
	{"/proc/net/udp6", "udp", "ipv6"},
}

func (m *Manager) scanProc() ([]PortListener, []string) {
	out := []PortListener{}
	seen := map[string]bool{}
	var warnings []string
	for _, file := range procScanFiles {
		content := m.readProcFile(file.path, &warnings)
		for _, listener := range parseProcListeners(content, file.protocol, file.family) {
			key := listenerKey(listener)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, listener)
		}
	}
	return out, warnings
}

func (m *Manager) readProcFile(path string, warnings *[]string) string {
	if m.opts.Host == nil {
		return ""
	}
	raw, err := m.opts.Host.ReadFile(path)
	if err != nil {
		*warnings = append(*warnings, "无法读取 "+path+"："+err.Error())
		return ""
	}
	return string(raw)
}

func parseProcListeners(content, protocol, family string) []PortListener {
	out := []PortListener{}
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] == "sl" {
			continue
		}
		if protocol == "tcp" && fields[3] != "0A" {
			continue
		}
		listener, ok := parseProcLocal(fields[1], protocol, family)
		if !ok {
			continue
		}
		out = append(out, listener)
	}
	return out
}

func parseProcLocal(local, protocol, family string) (PortListener, bool) {
	hexAddr, hexPort, ok := strings.Cut(local, ":")
	if !ok {
		return PortListener{}, false
	}
	portValue, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil || portValue == 0 {
		return PortListener{}, false
	}
	ip := decodeProcIP(hexAddr, family)
	if ip == nil {
		return PortListener{}, false
	}
	address := ip.String()
	if ip.IsUnspecified() {
		address = "*"
	}
	return PortListener{
		Protocol: protocol, Family: family, Address: address,
		Port: int(portValue), Rules: []PortRuleMatch{},
	}, true
}

// decodeProcIP reverses each 32-bit little-endian word of the kernel hex form.
func decodeProcIP(hexAddr, family string) net.IP {
	want := 4
	if family == "ipv6" {
		want = 16
	}
	if len(hexAddr) != want*2 {
		return nil
	}
	ip := make(net.IP, want)
	for i := 0; i < want; i++ {
		wordBase := (i / 4) * 8
		offset := wordBase + (3-i%4)*2
		value, err := strconv.ParseUint(hexAddr[offset:offset+2], 16, 8)
		if err != nil {
			return nil
		}
		ip[i] = byte(value)
	}
	return ip
}
