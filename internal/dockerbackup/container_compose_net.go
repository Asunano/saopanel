package dockerbackup

// Ports, networks and the unsupported-field ledger of a synthesized container
// project. A field this exporter cannot express is recorded, never guessed:
// the importer shows the same list to the operator.

import (
	"sort"
	"strings"

	"saopanel/internal/dockerctl"
)

func containerPorts(spec dockerctl.ContainerBackupSpec,
	unsupported *[]string) ([]string, []string) {
	var ports, expose []string
	seen := map[string]bool{}
	for _, key := range spec.Config.ExposedPorts {
		number, proto, ok := splitContainerPort(key)
		if !ok {
			*unsupported = append(*unsupported, "无法解析容器端口 "+key)
			continue
		}
		if proto != "tcp" && proto != "udp" {
			*unsupported = append(*unsupported, "端口协议 "+proto+" 无法在 Compose 中发布："+key)
			continue
		}
		bindings := spec.HostConfig.PortBindings[key]
		if len(bindings) == 0 {
			expose = append(expose, number+"/"+proto)
			continue
		}
		for _, binding := range bindings {
			value := formatContainerPort(number, proto, binding)
			if seen[value] {
				continue
			}
			seen[value] = true
			ports = append(ports, value)
		}
	}
	return ports, expose
}

func splitContainerPort(key string) (string, string, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", "", false
	}
	number, proto, found := strings.Cut(key, "/")
	number = strings.TrimSpace(number)
	if number == "" {
		return "", "", false
	}
	if !found {
		proto = "tcp"
	}
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto == "" {
		proto = "tcp"
	}
	return number, proto, true
}

func formatContainerPort(number, proto string, binding dockerctl.ContainerBackupPortBinding) string {
	hostIP := strings.TrimSpace(binding.HostIP)
	hostPort := strings.TrimSpace(binding.HostPort)
	container := number + "/" + proto
	switch {
	case hostIP != "" && hostPort != "":
		return formatHostIP(hostIP) + ":" + hostPort + ":" + container
	case hostIP != "":
		return formatHostIP(hostIP) + "::" + container
	case hostPort != "":
		return hostPort + ":" + container
	default:
		return container
	}
}

func formatHostIP(ip string) string {
	if strings.Contains(ip, ":") && !strings.HasPrefix(ip, "[") {
		return "[" + ip + "]"
	}
	return ip
}

func containerNetworkPlan(spec dockerctl.ContainerBackupSpec,
	unsupported *[]string) (string, []string) {
	mode := strings.TrimSpace(spec.HostConfig.NetworkMode)
	custom := map[string]bool{}
	for _, network := range spec.Networks {
		name := strings.TrimSpace(network.Name)
		switch name {
		case "", "bridge", "host", "none":
		default:
			custom[name] = true
			if network.IPAddress != "" || network.MACAddress != "" {
				*unsupported = append(*unsupported,
					"网络 "+name+" 的静态 IP/MAC 未重建，导入后由 Docker 分配")
			}
		}
	}
	switch mode {
	case "host", "none":
		if len(custom) > 0 {
			*unsupported = append(*unsupported,
				"容器使用 "+mode+" 网络，附加自定义网络未重建")
		}
		return mode, nil
	case "", "default", "bridge":
	default:
		if strings.HasPrefix(mode, "container:") {
			*unsupported = append(*unsupported,
				"容器使用 network_mode "+mode+"（依赖另一个容器），未重建")
			return "", nil
		}
		custom[mode] = true
	}
	if len(custom) == 0 {
		return "", nil
	}
	names := sortedKeys(custom)
	*unsupported = append(*unsupported,
		"自定义网络 "+strings.Join(names, "、")+" 需目标机预先存在，导入时不会自动创建")
	return "", names
}

func containerUnsupportedFields(spec dockerctl.ContainerBackupSpec) []string {
	host := spec.HostConfig
	var out []string
	if len(host.VolumesFrom) > 0 {
		out = append(out, "VolumesFrom 依赖另一个容器，未重建")
	}
	if len(host.Links) > 0 {
		out = append(out, "Links 是已废弃字段，未重建")
	}
	if host.PidMode != "" {
		out = append(out, "PidMode "+host.PidMode+" 未重建")
	}
	if host.IpcMode != "" && host.IpcMode != "private" {
		out = append(out, "IpcMode "+host.IpcMode+" 未重建")
	}
	if host.UTSMode != "" {
		out = append(out, "UTSMode "+host.UTSMode+" 未重建")
	}
	if host.UsernsMode != "" {
		out = append(out, "UsernsMode "+host.UsernsMode+" 未重建")
	}
	if len(host.ExtraHosts) > 0 {
		out = append(out, "ExtraHosts 未重建")
	}
	if len(host.DNS) > 0 || len(host.DNSSearch) > 0 || len(host.DNSOptions) > 0 {
		out = append(out, "自定义 DNS 配置未重建")
	}
	if host.LogDriver != "" && host.LogDriver != "json-file" {
		out = append(out, "日志驱动 "+host.LogDriver+" 未重建")
	}
	if host.CgroupParent != "" {
		out = append(out, "CgroupParent 未重建")
	}
	if host.AutoRemove {
		out = append(out, "AutoRemove 未重建")
	}
	if host.Runtime != "" {
		out = append(out, "Runtime "+host.Runtime+" 未重建")
	}
	if spec.Config.OpenStdin {
		out = append(out, "OpenStdin 未重建")
	}
	if spec.Config.Tty {
		out = append(out, "Tty 未重建")
	}
	sort.Strings(out)
	return out
}
