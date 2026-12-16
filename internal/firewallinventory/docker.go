package firewallinventory

import (
	"context"
	"encoding/json"
	"strings"
)

type dockerPSRow struct {
	Names string `json:"Names"`
	Ports string `json:"Ports"`
}

// inspectDocker marks published container ports. The command is a read-only
// docker ps; the inventory never touches DOCKER or DOCKER-USER.
func (m *Manager) inspectDocker(ctx context.Context, inv *Inventory) {
	if !m.lookPath("docker") {
		return
	}
	res, err := m.run(ctx, "docker", "ps", "--no-trunc", "--format", "{{json .}}")
	if err != nil || res.ExitCode != 0 {
		res, err = m.run(ctx, "docker", "ps", "--format", "{{json .}}")
	}
	if err != nil || res.ExitCode != 0 {
		inv.AddWarning("docker ps 读取失败；Docker 发布端口未标记")
		return
	}
	inv.DockerPorts = append(inv.DockerPorts, parseDockerPS(res.Stdout)...)
}

func parseDockerPS(output string) []DockerPort {
	out := []DockerPort{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row dockerPSRow
		if json.Unmarshal([]byte(line), &row) != nil || row.Ports == "" {
			continue
		}
		for _, mapping := range strings.Split(row.Ports, ",") {
			port, ok := parseDockerMapping(strings.TrimSpace(mapping), row.Names)
			if !ok {
				continue
			}
			key := port.Container + "|" + port.HostIP + "|" + port.HostPort + "|" +
				port.ContainerPort + "|" + port.Protocol
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, port)
		}
	}
	return out
}

func parseDockerMapping(mapping, container string) (DockerPort, bool) {
	if mapping == "" {
		return DockerPort{}, false
	}
	left, right, hasArrow := strings.Cut(mapping, "->")
	if !hasArrow {
		port, protocol, ok := parseDockerContainerPort(mapping)
		if !ok {
			return DockerPort{}, false
		}
		return DockerPort{
			Container: container, ContainerPort: port, Protocol: protocol,
			Published: false,
		}, true
	}
	containerPort, protocol, ok := parseDockerContainerPort(right)
	if !ok {
		return DockerPort{}, false
	}
	hostIP, hostPort := parseDockerHostSide(left)
	return DockerPort{
		Container: container, HostIP: hostIP, HostPort: hostPort,
		ContainerPort: containerPort, Protocol: protocol, Published: true,
	}, true
}

func parseDockerContainerPort(value string) (port, protocol string, ok bool) {
	value = strings.TrimSpace(value)
	protocol = "tcp"
	if slash := strings.LastIndexByte(value, '/'); slash > 0 {
		protocol = strings.ToLower(value[slash+1:])
		value = value[:slash]
	}
	if value == "" {
		return "", "", false
	}
	return value, protocol, true
}

func parseDockerHostSide(value string) (host, port string) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "[") {
		if end := strings.Index(value, "]"); end > 0 {
			host = value[1:end]
			rest := strings.TrimSpace(value[end+1:])
			return host, strings.TrimPrefix(rest, ":")
		}
	}
	if i := strings.LastIndexByte(value, ':'); i >= 0 {
		return value[:i], value[i+1:]
	}
	return "", value
}
