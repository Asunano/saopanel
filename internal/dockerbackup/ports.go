package dockerbackup

// Compose port inspection for the import preflight. Only published host ports
// can conflict, so the parser keeps the short forms ("8080:80",
// "127.0.0.1:8080:80/udp", "8000-8002:8000-8002") and the long mapping form
// ({published: 8080, protocol: udp}). A bare container port is not published
// and is skipped. The node-level parse lives in portscan.go; this file keeps
// the probe and the flat view the preflight reports.

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// hostPort is one published host port of one mapping. Service, File, Container
// and Raw are only for reporting: the probe uses IP, Number and Proto, and two
// mappings that publish the same address are one probe.
type hostPort struct {
	IP     string
	Number int
	Proto  string
	// Service and File name where the mapping comes from.
	Service string
	File    string
	// Container is the container side as written ("80", "8000-8002").
	Container string
	// Raw is the compose spelling for messages.
	Raw string
	// Overridden marks a mapping this restore rewrote, so a duplicate it
	// introduced is reported and a pre-existing one is not.
	Overridden bool
}

func formatHostPort(port hostPort) string {
	host := port.IP
	if host == "" {
		host = "0.0.0.0"
	}
	return fmt.Sprintf("%s:%d/%s", host, port.Number, port.Proto)
}

// bundlePorts reads every compose side file the manifest carries. An override
// file publishes ports too, and compose loads it on the default command, so the
// preflight has to see it.
func bundlePorts(bundle Bundle) ([]composePort, error) {
	var out []composePort
	for _, file := range bundle.Manifest.Files {
		name, ok := composeSideName(file.Path)
		if !ok {
			return nil, invalid("compose 文件名无效：" + file.Path)
		}
		if name == dotEnvFile {
			// .env publishes nothing and is not a compose document.
			continue
		}
		path := filepath.Join(bundle.ExtractDir, filepath.FromSlash(file.Path))
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, invalid("备份归档缺少可读取的 " + name)
		}
		items, err := parseComposePorts(body, name)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

// composeHostPorts is the flat, de-duplicated view of one document.
func composeHostPorts(body []byte) ([]hostPort, error) {
	items, err := parseComposePorts(body, composeMainFile)
	if err != nil {
		return nil, err
	}
	return flattenPorts(items), nil
}

// flattenPorts expands mappings and drops the duplicates: the same address
// published twice is one conflict, not two.
func flattenPorts(items []composePort) []hostPort {
	var out []hostPort
	seen := map[string]bool{}
	for _, item := range items {
		for _, port := range item.ports() {
			key := formatHostPort(port)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, port)
		}
	}
	return out
}

// ProbeHostPort reports whether the port can be bound right now. It is a
// preflight hint, not a reservation: the daemon binds later.
func ProbeHostPort(ip string, port int, proto string) error {
	network, packet := "tcp4", "udp4"
	if host, ok := ipv6Host(ip); ok {
		ip, network, packet = host, "tcp6", "udp6"
	}
	address := net.JoinHostPort(ip, strconv.Itoa(port))
	if proto == "udp" {
		conn, err := net.ListenPacket(packet, address)
		if err != nil {
			return err
		}
		return conn.Close()
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		return err
	}
	return listener.Close()
}

// ipv6Host unwraps an IPv6 literal ("::1" or "[::1]") so the probe can pick the
// v6 network; an IPv4 address or a host name keeps the v4 network.
func ipv6Host(raw string) (string, bool) {
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "["), "]")
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is6() {
		return "", false
	}
	return host, true
}

func parsePortNumber(raw string) (int, bool) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > 65535 {
		return 0, false
	}
	return value, true
}

// normalizePortToken renders "08090" and "8090" the same way, and keeps a range
// as "start-end".
func normalizePortToken(raw string) (string, bool) {
	start, end, ok := parsePortRange(raw)
	if !ok {
		return "", false
	}
	if end == start {
		return strconv.Itoa(start), true
	}
	return strconv.Itoa(start) + "-" + strconv.Itoa(end), true
}
