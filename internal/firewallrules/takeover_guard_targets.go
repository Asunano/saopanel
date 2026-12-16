package firewallrules

// Target-specific guard reads: the UFW pre-enable rule list, firewalld's
// permanent default-zone configuration and the nftables boot configuration.
// Each is a read; none enables a service or writes a rule.

import (
	"context"
	"strconv"
	"strings"
)

func (m *Manager) ufwTakeoverCoverage(ctx context.Context, ports []int,
	covered map[int]bool, notes *[]string) {
	if !m.hasBinary("ufw") {
		*notes = append(*notes, "ufw 未安装")
		return
	}
	res, err := m.run(ctx, "ufw", "show", "added")
	if err != nil || res.ExitCode != 0 {
		*notes = append(*notes, "无法读取 ufw show added")
		return
	}
	allowed := parseUFWAdded(res.Stdout)
	for _, port := range ports {
		if allowed.covers(port) {
			covered[port] = true
		}
	}
	*notes = append(*notes, "ufw show added")
}

func (m *Manager) firewalldTakeoverCoverage(ctx context.Context, ports []int,
	covered map[int]bool, notes *[]string) {
	zone, err := m.firewalldDefaultZone(ctx)
	if err != nil {
		*notes = append(*notes, err.Error())
		return
	}
	zones, err := m.firewalldRunRead(ctx, "--list-all-zones")
	if err != nil || zones.ExitCode != 0 {
		*notes = append(*notes, "无法读取 firewalld 永久 zone 配置")
		return
	}
	firewalldZoneCoverage(zones.Stdout, zone, ports, covered)
	*notes = append(*notes, "firewalld 永久默认 zone "+zone)
}

func (m *Manager) firewalldDefaultZone(ctx context.Context) (string, error) {
	res, err := m.firewalldRunRead(ctx, "--get-default-zone")
	if err != nil || res.ExitCode != 0 {
		return "", coded(CodeGuardFailed, "无法读取 firewalld 默认 zone")
	}
	return strings.TrimSpace(res.Stdout), nil
}

// firewalldRunRead uses firewall-offline-cmd when the daemon is not running and
// that binary exists; otherwise it asks firewall-cmd for the permanent config.
// A missing offline tool leaves the permanent read; if that also fails the
// guard fails closed.
func (m *Manager) firewalldRunRead(ctx context.Context, flag string) (ExecResult, error) {
	if m.hasBinary("firewall-offline-cmd") {
		res, err := m.run(ctx, "firewall-offline-cmd", flag)
		if err == nil && res.ExitCode == 0 {
			return res, nil
		}
	}
	return m.run(ctx, "firewall-cmd", "--permanent", flag)
}

// firewalldZoneCoverage reads only the default zone block. A block target of
// ACCEPT makes every port reachable; services and ports name the rest. Rich
// rules are not trusted, so the guard fails closed when they are the only path.
func firewalldZoneCoverage(text, zone string, ports []int, covered map[int]bool) {
	block, ok := firewalldZoneBlock(text, zone)
	if !ok {
		return
	}
	for _, line := range block {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "target":
			if strings.EqualFold(value, "ACCEPT") {
				for _, port := range ports {
					covered[port] = true
				}
			}
		case "services":
			firewalldServicesCoverage(value, ports, covered)
		case "ports":
			firewalldPortsCoverage(value, ports, covered)
		}
	}
}

func firewalldZoneBlock(text, zone string) ([]string, bool) {
	var block []string
	inBlock := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			name := strings.TrimSpace(strings.TrimSuffix(trimmed, "(active)"))
			inBlock = name == zone
			continue
		}
		if inBlock {
			block = append(block, trimmed)
		}
	}
	return block, block != nil
}

func firewalldServicesCoverage(value string, ports []int, covered map[int]bool) {
	for _, service := range strings.Fields(value) {
		mapped, ok := takeoverServicePorts[strings.ToLower(service)]
		if !ok {
			continue
		}
		for _, port := range ports {
			if mapped == strconv.Itoa(port) {
				covered[port] = true
			}
		}
	}
}

func firewalldPortsCoverage(value string, ports []int, covered map[int]bool) {
	for _, item := range strings.Fields(value) {
		spec := item
		if slash := strings.LastIndexByte(item, '/'); slash > 0 {
			spec = strings.ReplaceAll(item[:slash], ":", "-")
		}
		for _, port := range ports {
			if portCovered(spec, port) {
				covered[port] = true
			}
		}
	}
}

// nftTakeoverCoverage estimates the boot configuration. Enabling the nftables
// service loads /etc/nftables.conf; a drop policy there without a matching
// accept for a retained port would lock the operator out.
func (m *Manager) nftTakeoverCoverage(ctx context.Context, ports []int,
	covered map[int]bool, notes *[]string) {
	raw, err := m.opts.Host.ReadFile("/etc/nftables.conf")
	if err != nil {
		for _, port := range ports {
			covered[port] = true
		}
		*notes = append(*notes,
			"无法读取 /etc/nftables.conf；启用服务可能失败，但不会据此确认放行")
		return
	}
	text := string(raw)
	filtered := nftConfigHasDropInput(text)
	if !filtered {
		for _, port := range ports {
			covered[port] = true
		}
		*notes = append(*notes, "/etc/nftables.conf 没有入站 drop base chain")
		return
	}
	for _, line := range strings.Split(text, "\n") {
		for _, port := range ports {
			if nftConfigLineCovers(line, port) {
				covered[port] = true
			}
		}
	}
	*notes = append(*notes, "按 /etc/nftables.conf 文本估算放行（heuristic）")
}

func nftConfigHasDropInput(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "hook input") {
			continue
		}
		if strings.Contains(lower, "policy drop") || strings.Contains(lower, "policy reject") {
			return true
		}
	}
	return false
}

func nftConfigLineCovers(line string, port int) bool {
	lower := strings.ToLower(line)
	if !strings.Contains(lower, "accept") || !strings.Contains(lower, "dport") {
		return false
	}
	if strings.Contains(lower, "saddr") && !strings.Contains(lower, "0.0.0.0/0") &&
		!strings.Contains(lower, "::/0") {
		return false
	}
	fields := strings.Fields(lower)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] != "dport" && fields[i] != "dports" {
			continue
		}
		value := strings.Trim(fields[i+1], "{,;")
		return portCovered(strings.ReplaceAll(value, ":", "-"), port)
	}
	return false
}
