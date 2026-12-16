package dockerbackup

// Published ports of a compose document, read as YAML nodes rather than through
// a decoded map: the preflight only needs the numbers, but an override must edit
// the exact scalar that holds the host side, and a re-serialized document would
// rewrite comments and indentation the user owns. One parse serves both.

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// composePort is one published mapping of one service. HostRaw and Container
// are the tokens as written ("8090", "8000-8002"); node is the scalar carrying
// the host side (the whole "8090:80" for the short syntax, the published value
// for the long one), and hostOffset is where the host token starts inside
// node.Value, so a rewrite can patch those bytes and nothing else.
type composePort struct {
	File       string
	Service    string
	IP         string
	HostRaw    string
	Container  string
	Proto      string
	Raw        string
	node       *yaml.Node
	hostOffset int
	// rewritten marks a mapping this restore changed; it is set on the
	// effective copy only.
	rewritten bool
}

// ports expands one mapping into one hostPort per published number. A range
// stays one mapping for matching but is several ports for probing.
func (p composePort) ports() []hostPort {
	start, end, ok := parsePortRange(p.HostRaw)
	if !ok {
		return nil
	}
	out := make([]hostPort, 0, end-start+1)
	for number := start; number <= end; number++ {
		out = append(out, hostPort{IP: p.IP, Number: number, Proto: p.Proto,
			Service: p.Service, File: p.File, Container: p.Container, Raw: p.Raw})
	}
	return out
}

// parseComposePorts reads every published mapping of one compose document. A
// bare container port is not published and is skipped, and so is a token that
// is not a port or a range: neither can bind a host port.
func parseComposePorts(body []byte, file string) ([]composePort, error) {
	root, err := composeRoot(body, file)
	if err != nil {
		return nil, err
	}
	services := mappingValue(root, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []composePort
	for i := 0; i+1 < len(services.Content); i += 2 {
		service := services.Content[i].Value
		ports := mappingValue(services.Content[i+1], "ports")
		if ports == nil || ports.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range ports.Content {
			out = append(out, portItems(item, file, service)...)
		}
	}
	return out, nil
}

func composeRoot(body []byte, file string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, invalid(file + " 无法解析")
	}
	if len(doc.Content) == 0 {
		if file == composeMainFile {
			return nil, invalid(file + " 为空")
		}
		// An empty side file is valid compose input and publishes nothing.
		return nil, nil
	}
	return doc.Content[0], nil
}

// mappingValue returns the value node of one key. Duplicate keys are not a
// concern here: compose itself refuses them, and the first one is the mapping.
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func portItems(item *yaml.Node, file, service string) []composePort {
	var port composePort
	var ok bool
	switch item.Kind {
	case yaml.ScalarNode:
		port, ok = shortPort(item, file, service)
	case yaml.MappingNode:
		port, ok = longPort(item, file, service)
	}
	if !ok {
		return nil
	}
	return []composePort{port}
}

// shortPort reads "8090:80", "127.0.0.1:8090:80/udp" or "8000-8002:8000-8002".
func shortPort(node *yaml.Node, file, service string) (composePort, bool) {
	ip, host, container, proto, offset, ok := splitShortPort(node.Value)
	if !ok {
		return composePort{}, false
	}
	return composePort{File: file, Service: service, IP: ip, HostRaw: host,
		Container: container, Proto: proto, Raw: node.Value,
		node: node, hostOffset: offset}, true
}

// splitShortPort splits the short syntax. A bare container port has no host
// side and reports ok=false.
func splitShortPort(value string) (ip, host, container, proto string, offset int, ok bool) {
	value = strings.TrimSpace(value)
	proto = "tcp"
	if idx := strings.LastIndex(value, "/"); idx >= 0 {
		proto = strings.ToLower(strings.TrimSpace(value[idx+1:]))
		value = value[:idx]
	}
	if proto != "tcp" && proto != "udp" {
		return "", "", "", "", 0, false
	}
	parts := strings.Split(value, ":")
	if len(parts) < 2 {
		return "", "", "", "", 0, false
	}
	for _, part := range parts {
		if part != strings.TrimSpace(part) || part == "" {
			return "", "", "", "", 0, false
		}
	}
	host = parts[len(parts)-2]
	container = parts[len(parts)-1]
	if !validPortRange(host) || !validPortRange(container) {
		return "", "", "", "", 0, false
	}
	if len(parts) > 2 {
		ip = strings.Join(parts[:len(parts)-2], ":")
	}
	// The host token starts after the address prefix, if any.
	for _, part := range parts[:len(parts)-2] {
		offset += len(part) + 1
	}
	return ip, host, container, proto, offset, true
}

// longPort reads {target: 80, published: 8090, protocol: udp, host_ip: ...}.
func longPort(node *yaml.Node, file, service string) (composePort, bool) {
	target := mappingValue(node, "target")
	published := mappingValue(node, "published")
	if target == nil || published == nil {
		return composePort{}, false
	}
	proto := strings.ToLower(strings.TrimSpace(scalarText(mappingValue(node, "protocol"))))
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return composePort{}, false
	}
	host := strings.TrimSpace(published.Value)
	container := strings.TrimSpace(target.Value)
	if !validPortRange(host) || !validPortRange(container) {
		return composePort{}, false
	}
	return composePort{File: file, Service: service,
		IP:      strings.TrimSpace(scalarText(mappingValue(node, "host_ip"))),
		HostRaw: host, Container: container, Proto: proto,
		Raw: "published: " + host, node: published}, true
}

func scalarText(node *yaml.Node) string {
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	return node.Value
}

// validPortRange accepts "8090" and "8000-8002" inside 1..65535.
func validPortRange(raw string) bool {
	_, _, ok := parsePortRange(raw)
	return ok
}

func parsePortRange(raw string) (start, end int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, 0, false
	}
	bounds := strings.SplitN(raw, "-", 2)
	start, ok = parsePortNumber(bounds[0])
	if !ok {
		return 0, 0, false
	}
	end = start
	if len(bounds) == 2 {
		end, ok = parsePortNumber(bounds[1])
		if !ok || end < start {
			return 0, 0, false
		}
	}
	return start, end, true
}
