package firewallinventory

// P13-3 local port scan. The only command is `ss -lntup`; when ss is missing or
// fails the reader falls back to /proc/net. Both are read-only and local. There
// is no nmap, no remote probe and no packet sent.

import (
	"context"
	"errors"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScanSchemaVersion is the scan DTO version.
const ScanSchemaVersion = 1

// PortScan is the answer to POST /v1/firewall/scan.
type PortScan struct {
	SchemaVersion int            `json:"schema_version"`
	GeneratedAt   time.Time      `json:"generated_at"`
	Available     bool           `json:"available"`
	Tool          string         `json:"tool,omitempty"`
	Listeners     []PortListener `json:"listeners"`
	Warnings      []string       `json:"warnings"`
}

// PortListener is one local listening socket. Docker means a published
// container port overlaps it; that is a warning, never a claim of control.
type PortListener struct {
	Protocol string          `json:"protocol"`
	Family   string          `json:"family"`
	Address  string          `json:"address"`
	Port     int             `json:"port"`
	Process  string          `json:"process,omitempty"`
	Docker   bool            `json:"docker,omitempty"`
	Rules    []PortRuleMatch `json:"rules"`
}

// PortRuleMatch names one managed rule whose port range covers this listener.
type PortRuleMatch struct {
	Ref       string `json:"ref"`
	Marker    string `json:"marker,omitempty"`
	Backend   string `json:"backend"`
	Chain     string `json:"chain,omitempty"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
}

var ssProcessRE = regexp.MustCompile(`users:\(\("([^"]+)"`)

// Scan answers POST /v1/firewall/scan. The inventory now carries the same
// listener snapshot it needed for the status column, so scan reads the host
// once and returns that snapshot instead of running ss a second time.
func (m *Manager) Scan(ctx context.Context) (PortScan, error) {
	inv, err := m.InspectStatus(ctx)
	if err != nil {
		return PortScan{}, err
	}
	if inv.Scan == nil {
		return PortScan{}, errors.New("firewall inventory: scan snapshot is missing")
	}
	return *inv.Scan, nil
}

// scanInventory runs the one local listener scan and annotates it against the
// inventory the caller already read.
func (m *Manager) scanInventory(ctx context.Context, inv *Inventory) PortScan {
	out := PortScan{
		SchemaVersion: ScanSchemaVersion, GeneratedAt: m.opts.Now().UTC(),
		Listeners: []PortListener{}, Warnings: []string{},
	}
	listeners, tool, warnings := m.scanListeners(ctx)
	out.Listeners, out.Tool = listeners, tool
	out.Warnings = append(out.Warnings, warnings...)
	out.Available = len(listeners) > 0 || len(warnings) == 0
	annotateListeners(out.Listeners, *inv)
	sort.SliceStable(out.Listeners, func(i, j int) bool {
		a, b := out.Listeners[i], out.Listeners[j]
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		if a.Address != b.Address {
			return a.Address < b.Address
		}
		return a.Port < b.Port
	})
	return out
}

func (m *Manager) scanListeners(ctx context.Context) ([]PortListener, string, []string) {
	if m.lookPath("ss") {
		res, err := m.run(ctx, "ss", "-lntup")
		if err == nil && res.ExitCode == 0 {
			out := parseSSListeners(res.Stdout)
			if len(out) > 0 || strings.TrimSpace(res.Stdout) != "" {
				return out, "ss", nil
			}
		}
	}
	listeners, warnings := m.scanProc()
	if len(listeners) == 0 && len(warnings) == 0 {
		warnings = append(warnings, "ss 与 /proc/net 都没有可读的监听端口")
	}
	return listeners, "/proc", warnings
}

func parseSSListeners(output string) []PortListener {
	out := []PortListener{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Netid") || strings.HasPrefix(line, "State") {
			continue
		}
		listener, ok := parseSSLine(line)
		if !ok {
			continue
		}
		key := listenerKey(listener)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, listener)
	}
	return out
}

func parseSSLine(line string) (PortListener, bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return PortListener{}, false
	}
	protocol := ssProtocol(fields)
	state := ssState(fields)
	if protocol == "tcp" && state != "LISTEN" {
		return PortListener{}, false
	}
	for i := 0; i < len(fields); i++ {
		address, family, port, ok := splitSSAddress(fields[i])
		if !ok {
			continue
		}
		return PortListener{
			Protocol: protocol, Family: family, Address: address, Port: port,
			Process: ssProcess(line),
		}, true
	}
	return PortListener{}, false
}

func ssProtocol(fields []string) string {
	for _, field := range fields {
		switch strings.ToLower(field) {
		case "tcp", "udp":
			return strings.ToLower(field)
		}
	}
	return "tcp"
}

func ssState(fields []string) string {
	for _, field := range fields {
		switch field {
		case "LISTEN", "UNCONN", "ESTAB":
			return field
		}
	}
	return ""
}

// splitSSAddress reads one `local_address:port` field. `*:port` and
// `[::]:port` are valid wildcard forms; a peer field ending in `:*` is not.
func splitSSAddress(value string) (string, string, int, bool) {
	value = strings.TrimSpace(value)
	idx := strings.LastIndexByte(value, ':')
	if idx <= 0 || idx+1 >= len(value) {
		return "", "", 0, false
	}
	port, err := strconv.Atoi(value[idx+1:])
	if err != nil || port < 1 || port > 65535 {
		return "", "", 0, false
	}
	host := value[:idx]
	if host == "*" {
		return "*", "both", port, true
	}
	if host == "0.0.0.0" {
		return "*", "ipv4", port, true
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if zone := strings.LastIndexByte(host, '%'); zone > 0 {
		host = host[:zone]
	}
	if strings.Contains(host, ":") {
		if net.ParseIP(host) == nil {
			return "", "", 0, false
		}
		return host, "ipv6", port, true
	}
	if net.ParseIP(host) == nil {
		return "", "", 0, false
	}
	return host, "ipv4", port, true
}

func ssProcess(line string) string {
	m := ssProcessRE.FindStringSubmatch(line)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func listenerKey(listener PortListener) string {
	return listener.Protocol + "|" + listener.Family + "|" + listener.Address + "|" +
		strconv.Itoa(listener.Port)
}

// annotateListeners attaches Docker and managed-rule facts. A managed rule with
// no port (icmp/all) matches every port of its protocol; a specific rule only
// matches when its range contains the listener port.
func annotateListeners(listeners []PortListener, inv Inventory) {
	for i := range listeners {
		listener := &listeners[i]
		listener.Rules = []PortRuleMatch{}
		listener.Docker = dockerListener(listener, inv.DockerPorts)
		for _, rule := range inv.Rules {
			if !rule.Managed || !ruleFamilyMatches(rule.Family, listener.Family) ||
				!protocolCompatible(rule.Protocol, listener.Protocol) {
				continue
			}
			if rule.Ports != "" && !portsContain(rule.Ports, strconv.Itoa(listener.Port)) {
				continue
			}
			listener.Rules = append(listener.Rules, PortRuleMatch{
				Ref: rule.Ref, Marker: rule.Marker, Backend: rule.Backend,
				Chain: rule.Chain, Direction: rule.Direction, Action: rule.Action,
			})
		}
	}
}

func ruleFamilyMatches(rule, listener string) bool {
	switch rule {
	case "", "both":
		return true
	default:
		return rule == listener
	}
}

func dockerListener(listener *PortListener, ports []DockerPort) bool {
	for _, port := range ports {
		if !port.Published || port.HostPort == "" ||
			ruleProtocolMismatch(port.Protocol, listener.Protocol) {
			continue
		}
		if port.HostPort == strconv.Itoa(listener.Port) {
			return true
		}
	}
	return false
}

func ruleProtocolMismatch(rule, want string) bool {
	return rule != "" && rule != "all" && rule != want
}
