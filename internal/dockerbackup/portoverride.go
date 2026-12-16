package dockerbackup

// Port overrides: the caller may move a published host port of the bundle (the
// preflight found 8090 busy, so restore it on 18090) without touching the
// archive. The request names the mapping with the old host side; the plan
// resolves that to exactly one mapping of one compose file, and the compose
// writer patches only the host token of that mapping.

import (
	"strings"

	"saopanel/pkg/protocol"
)

// appliedPortOverride is one resolved rewrite: which mapping, and the host token
// to write in its place.
type appliedPortOverride struct {
	File      string
	Service   string
	IP        string
	Proto     string
	Container string
	Old       string
	New       string
}

// matchesTarget identifies the mapping a rewrite edits. Old is the token as the
// file writes it, so a mapping is rewritten at most once.
func (change appliedPortOverride) matchesTarget(port composePort) bool {
	return port.File == change.File && port.Service == change.Service &&
		port.HostRaw == change.Old && port.Container == change.Container &&
		port.Proto == change.Proto
}

// portSpec is one parsed "old" or "new" value: a host token, an optional
// container token to match, and an optional protocol.
type portSpec struct {
	hostRaw   string
	container string
	proto     string
}

// parsePortSpec accepts "8090", "8090:80", "8000-8002:8000-8002" and the same
// with a /tcp or /udp suffix. An address prefix is refused: the bind address is
// not the caller's to change, and ignoring it would silently match every
// mapping of that port.
func parsePortSpec(raw, field string) (portSpec, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return portSpec{}, invalid("port_overrides 的 " + field + " 不能为空")
	}
	spec := portSpec{}
	if idx := strings.LastIndex(value, "/"); idx >= 0 {
		spec.proto = strings.ToLower(strings.TrimSpace(value[idx+1:]))
		value = value[:idx]
		if spec.proto != "tcp" && spec.proto != "udp" {
			return portSpec{}, invalid("port_overrides 的协议只能是 tcp 或 udp：" + raw)
		}
	}
	parts := strings.Split(value, ":")
	if len(parts) > 2 {
		return portSpec{}, invalid("port_overrides 的 " + field +
			" 只接受 端口 或 主机端口:容器端口：" + raw)
	}
	host, ok := normalizePortToken(parts[0])
	if !ok {
		return portSpec{}, invalid("port_overrides 的 " + field + " 不是 1-65535 的端口：" + raw)
	}
	spec.hostRaw = host
	if len(parts) == 2 {
		container, ok := normalizePortToken(parts[1])
		if !ok {
			return portSpec{}, invalid("port_overrides 的 " + field + " 容器端口无效：" + raw)
		}
		spec.container = container
	}
	return spec, nil
}

// resolvePortOverrides turns the request into rewrites, or refuses the restore:
// an override that matches nothing is a caller mistake, and guessing which port
// was meant would hide it.
func resolvePortOverrides(items []composePort,
	reqs []protocol.DockerBackupPortOverride) ([]appliedPortOverride, error) {
	out := make([]appliedPortOverride, 0, len(reqs))
	for _, req := range reqs {
		item, err := matchPortOverride(items, req)
		if err != nil {
			return nil, err
		}
		change, err := planPortOverride(item, req)
		if err != nil {
			return nil, err
		}
		for _, existing := range out {
			if existing.matchesTarget(item) {
				return nil, invalid("port_overrides 重复改写了同一个端口映射：" +
					item.Service + " " + item.Raw)
			}
		}
		out = append(out, change)
	}
	return out, nil
}

func planPortOverride(item composePort,
	req protocol.DockerBackupPortOverride) (appliedPortOverride, error) {
	spec, err := parsePortSpec(req.New, "new")
	if err != nil {
		return appliedPortOverride{}, err
	}
	if spec.container != "" && spec.container != item.Container {
		return appliedPortOverride{}, invalid("port_overrides 的 new 容器端口与现有映射不一致：" +
			spec.container + " != " + item.Container)
	}
	if spec.proto != "" && spec.proto != item.Proto {
		return appliedPortOverride{}, invalid("port_overrides 的 new 协议与现有映射不一致：" +
			spec.proto + " != " + item.Proto)
	}
	oldStart, oldEnd, _ := parsePortRange(item.HostRaw)
	newStart, newEnd, _ := parsePortRange(spec.hostRaw)
	if newEnd-newStart != oldEnd-oldStart {
		return appliedPortOverride{}, invalid("port_overrides 的 new 主机端口范围长度必须与 old 一致：" +
			item.HostRaw + " -> " + spec.hostRaw)
	}
	return appliedPortOverride{File: item.File, Service: item.Service, IP: item.IP,
		Proto: item.Proto, Container: item.Container, Old: item.HostRaw,
		New: spec.hostRaw}, nil
}

func matchPortOverride(items []composePort,
	req protocol.DockerBackupPortOverride) (composePort, error) {
	file := strings.TrimSpace(req.File)
	if file == "" {
		file = composeMainFile
	}
	if _, ok := composeSideName("compose/" + file); !ok {
		return composePort{}, invalid("port_overrides 的 file 不是备份中的 compose 文件：" + file)
	}
	old, err := parsePortSpec(req.Old, "old")
	if err != nil {
		return composePort{}, err
	}
	service := strings.TrimSpace(req.Service)
	var matches []composePort
	for _, item := range items {
		if item.File != file {
			continue
		}
		if service != "" && item.Service != service {
			continue
		}
		if !hostMatches(item, old) || !containerMatches(item, old) ||
			(old.proto != "" && item.Proto != old.proto) {
			continue
		}
		matches = append(matches, item)
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return composePort{}, invalid("port_overrides 未匹配到 " + req.Old + "（" +
			file + describeService(service) + "）；当前发布端口：" +
			describePorts(items, file, service))
	default:
		return composePort{}, invalid("port_overrides 匹配到多个端口映射：" + req.Old +
			"，请指定 service 或 file")
	}
}

func hostMatches(item composePort, spec portSpec) bool {
	host, ok := normalizePortToken(item.HostRaw)
	return ok && host == spec.hostRaw
}

func containerMatches(item composePort, spec portSpec) bool {
	if spec.container == "" {
		return true
	}
	container, ok := normalizePortToken(item.Container)
	return ok && container == spec.container
}

func describeService(service string) string {
	if service == "" {
		return ""
	}
	return "，服务 " + service
}

// describePorts lists what the bundle publishes, so the error itself tells the
// caller which old value to name.
func describePorts(items []composePort, file, service string) string {
	var parts []string
	for _, item := range items {
		if item.File != file || (service != "" && item.Service != service) {
			continue
		}
		parts = append(parts, item.Service+"="+item.Raw)
		if len(parts) == maxListedPorts {
			return strings.Join(parts, "，") + "…"
		}
	}
	if len(parts) == 0 {
		return "（该文件没有发布主机端口）"
	}
	return strings.Join(parts, "，")
}

// maxListedPorts bounds an error message: the full set is in the preflight
// answer's published_ports.
const maxListedPorts = 8

// applyPortOverrides rewrites the host token of every planned mapping and keeps
// everything else, including the node a rewrite will edit.
func applyPortOverrides(items []composePort,
	rewrites []appliedPortOverride) []composePort {
	out := make([]composePort, len(items))
	copy(out, items)
	for i := range out {
		for _, change := range rewrites {
			if change.matchesTarget(out[i]) {
				out[i].HostRaw = change.New
				out[i].rewritten = true
				break
			}
		}
	}
	return out
}

// bindAddress is the address a mapping really listens on: compose's empty
// host_ip is every interface.
func bindAddress(ip string) string {
	if strings.TrimSpace(ip) == "" {
		return "0.0.0.0"
	}
	return ip
}

// portMappings is the reporting view of a bundle's ports.
func portMappings(items []composePort) []protocol.DockerBackupPortMapping {
	var out []protocol.DockerBackupPortMapping
	for _, item := range items {
		start, end, ok := parsePortRange(item.HostRaw)
		if !ok {
			continue
		}
		for number := start; number <= end; number++ {
			out = append(out, protocol.DockerBackupPortMapping{
				File: item.File, Service: item.Service, Host: bindAddress(item.IP),
				Port: number, Proto: item.Proto, Container: item.Container,
				Raw: item.Raw})
		}
	}
	return out
}

// portChanges is the reporting view of the rewrites a restore wrote.
func portChanges(rewrites []appliedPortOverride) []protocol.DockerBackupRestorePort {
	out := make([]protocol.DockerBackupRestorePort, 0, len(rewrites))
	for _, change := range rewrites {
		out = append(out, protocol.DockerBackupRestorePort{
			File: change.File, Service: change.Service, Host: bindAddress(change.IP),
			Proto: change.Proto, Container: change.Container,
			Old: change.Old, New: change.New})
	}
	return out
}
