package dockerctl

// Published-port parsing for the create form. The accepted grammar is the small
// subset the page can produce: "container", "host:container" and
// "ip:host:container", each with an optional "/tcp" or "/udp" suffix. The value
// is normalised before it reaches the daemon so two spellings of the same
// binding cannot mean different things at the panel and at the agent.

import (
	"net"
	"strconv"
	"strings"
)

// MaxPortSpecs bounds one create request.
const MaxPortSpecs = 32

// ParsePortSpec validates one published-port spec. An empty protocol means TCP;
// an empty host port means "let Docker pick".
func ParsePortSpec(raw string) (PortBinding, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return PortBinding{}, requestInvalid("端口映射不能为空")
	}
	if len(s) > 64 {
		return PortBinding{}, requestInvalid("端口映射过长")
	}
	proto := "tcp"
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		proto = strings.ToLower(s[idx+1:])
		s = s[:idx]
		if proto != "tcp" && proto != "udp" {
			return PortBinding{}, requestInvalid("端口协议只能是 tcp 或 udp")
		}
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return PortBinding{}, requestInvalid("端口映射格式无效")
	}
	out := PortBinding{Protocol: proto}
	switch len(parts) {
	case 1:
		port, err := parsePort(parts[0], "容器端口")
		if err != nil {
			return PortBinding{}, err
		}
		out.ContainerPort = port
	case 2:
		host, err := parsePort(parts[0], "宿主端口")
		if err != nil {
			return PortBinding{}, err
		}
		port, err := parsePort(parts[1], "容器端口")
		if err != nil {
			return PortBinding{}, err
		}
		out.HostPort, out.ContainerPort = host, port
	case 3:
		ip := strings.TrimSpace(parts[0])
		if net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
			return PortBinding{}, requestInvalid("端口映射的 IP 只支持 IPv4")
		}
		host, err := parsePort(parts[1], "宿主端口")
		if err != nil {
			return PortBinding{}, err
		}
		port, err := parsePort(parts[2], "容器端口")
		if err != nil {
			return PortBinding{}, err
		}
		out.HostIP, out.HostPort, out.ContainerPort = ip, host, port
	}
	return out, nil
}

func parsePort(raw, label string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > 65535 {
		return 0, requestInvalid(label + "必须在 1-65535 之间")
	}
	return n, nil
}

// Spec renders the canonical spelling, so a normalised request is stable
// through the panel/agent link and in audit records.
func (p PortBinding) Spec() string {
	proto := p.Protocol
	if proto == "" {
		proto = "tcp"
	}
	container := strconv.Itoa(p.ContainerPort) + "/" + proto
	switch {
	case p.HostIP != "" && p.HostPort > 0:
		return p.HostIP + ":" + strconv.Itoa(p.HostPort) + ":" + container
	case p.HostPort > 0:
		return strconv.Itoa(p.HostPort) + ":" + container
	default:
		return container
	}
}
