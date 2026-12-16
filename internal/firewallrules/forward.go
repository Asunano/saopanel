package firewallrules

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"
)

func normalizeForward(req AddForwardRequest) (AddForwardRequest, string, string, error) {
	backend := strings.ToLower(strings.TrimSpace(req.Backend))
	family := strings.ToLower(strings.TrimSpace(req.Family))
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	switch backend {
	case "ufw", "firewalld":
		return req, "", "", codedf(CodeUnsupported,
			"%s DNAT 在本版本不受支持；请选择 iptables、ip6tables 或 nftables 后端", backend)
	case "iptables", "ip6tables", "nftables":
	default:
		return req, "", "", coded(CodeArgsInvalid,
			"backend 必须是 iptables、ip6tables 或 nftables")
	}
	wantFamily := "ipv4"
	if backend == "ip6tables" {
		wantFamily = "ipv6"
	}
	if family == "" {
		family = wantFamily
	}
	if backend == "ip6tables" && family != "ipv6" {
		return req, "", "", codedf(CodeArgsInvalid,
			"backend=%s 需要 family=ipv6", backend)
	}
	if backend == "nftables" && family != "ipv4" && family != "ipv6" {
		return req, "", "", coded(CodeArgsInvalid,
			"nftables DNAT 的 family 必须是 ipv4 或 ipv6")
	}
	if backend == "iptables" && family != "ipv4" {
		return req, "", "", coded(CodeArgsInvalid,
			"backend=iptables 需要 family=ipv4")
	}
	if protocol != "tcp" && protocol != "udp" {
		return req, "", "", coded(CodeArgsInvalid, "DNAT 只接受 tcp 或 udp")
	}
	if req.PublicPort < 1 || req.PublicPort > 65535 {
		return req, "", "", coded(CodeArgsInvalid, "public_port 必须是 1-65535")
	}
	if req.DestinationPort < 1 || req.DestinationPort > 65535 {
		return req, "", "", coded(CodeArgsInvalid, "destination_port 必须是 1-65535")
	}
	ip := net.ParseIP(strings.TrimSpace(req.DestinationIP))
	if ip == nil {
		return req, "", "", coded(CodeArgsInvalid, "destination_ip 必须是 IP 地址")
	}
	if (ip.To4() != nil) != (family == "ipv4") {
		return req, "", "", coded(CodeArgsInvalid,
			"destination_ip 的地址族与 backend/family 不一致")
	}
	note, err := normalizeNote(req.Note)
	if err != nil {
		return req, "", "", err
	}
	req.Backend, req.Family, req.Protocol = backend, family, protocol
	req.DestinationIP = ip.String()
	req.Note = note
	return req, note, family, nil
}

// AddForward adds the DNAT rule and, when asked, the matching FORWARD accept.
// The default policy is only read through /proc, never changed.
func (m *Manager) AddForward(ctx context.Context, req AddForwardRequest) (AddForwardResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return AddForwardResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	backend, err := m.effectiveBackend(req.Backend)
	if err != nil {
		return AddForwardResult{}, err
	}
	req.Backend = backend
	norm, note, _, err := normalizeForward(req)
	if err != nil {
		return AddForwardResult{}, err
	}
	binary := norm.Backend
	if binary == "nftables" {
		binary = "nft"
	}
	if !m.hasBinary(binary) {
		return AddForwardResult{}, coded(CodeUnsupported,
			"主机没有安装 "+binary+"，无法添加 DNAT")
	}
	id, err := NewID()
	if err != nil {
		return AddForwardResult{}, coded(CodeUnavailable, "无法生成规则标识")
	}
	if norm.Backend == "nftables" {
		return m.addForwardNFT(ctx, norm, id, note)
	}
	return m.addForwardIPTables(ctx, norm, id, note)
}

func (m *Manager) addForwardIPTables(ctx context.Context, norm AddForwardRequest,
	id, note string) (AddForwardResult, error) {
	binary := norm.Backend
	marker := markerOf(id)
	comment := commentFor(marker, note)
	count, warnings, err := m.iptablesMarkerCount(ctx, binary, marker, forwardChains)
	if err != nil {
		return AddForwardResult{}, err
	}
	if count > 0 {
		return AddForwardResult{}, coded(CodeExists, "相同规则标识已存在于主机")
	}
	added, addedWarnings, err := m.writeForwardGroup(ctx, binary, marker, comment, norm)
	warnings = append(warnings, addedWarnings...)
	if err != nil {
		return AddForwardResult{}, err
	}
	ipForward, forwardWarnings := m.readForwarding(ctx, norm.Family)
	warnings = append(warnings, forwardWarnings...)
	persist, persistWarnings := m.persist(ctx, binary)
	m.recordPersist(binary, persist)
	warnings = append(warnings, persistWarnings...)
	if !persist.Saved {
		warnings = append(warnings, "DNAT 已生效但未持久化；重启后可能丢失")
	}
	return buildForwardResult(id, marker, norm, ipForward, added, "", persist, warnings), nil
}

func (m *Manager) addForwardNFT(ctx context.Context, norm AddForwardRequest,
	id, note string) (AddForwardResult, error) {
	norm.Note = note
	added, warnings, err := m.addNFTForward(ctx, norm, id)
	if err != nil {
		return AddForwardResult{}, err
	}
	if norm.ForwardRule {
		warnings = append(warnings,
			"nft forward accept 只在本表 forward 链生效；其他表的 FORWARD DROP/默认策略仍可能拦截转发")
	}
	ipForward, forwardWarnings := m.readForwarding(ctx, norm.Family)
	warnings = append(warnings, forwardWarnings...)
	persist, persistWarnings := m.persistNFT(ctx)
	m.recordPersist("nftables", persist)
	warnings = append(warnings, persistWarnings...)
	if persist.Attempted && !persist.Saved {
		warnings = append(warnings, nftPersistWarning)
	}
	return buildForwardResult(id, markerOf(id), norm, ipForward, added,
		nftFamily+" "+nftTable, persist, warnings), nil
}

func buildForwardResult(id, marker string, norm AddForwardRequest, ipForward bool,
	added int, native string, persist PersistResult, warnings []string) AddForwardResult {
	rules := []RuleTarget{nftForwardTarget(norm)}
	if norm.Backend != "nftables" {
		rules = []RuleTarget{{
			Family: norm.Family, Direction: "in", Action: "allow",
			Protocol: norm.Protocol, Port: strconv.Itoa(norm.PublicPort),
			Source: defaultSource(norm.Family), Chain: "PREROUTING",
		}}
	}
	return AddForwardResult{
		SchemaVersion: SchemaVersion, ID: id, Marker: marker,
		Backend: norm.Backend, Family: norm.Family, Protocol: norm.Protocol,
		PublicPort: norm.PublicPort, DestinationIP: norm.DestinationIP,
		DestinationPort: norm.DestinationPort, ForwardRule: norm.ForwardRule,
		IPForward: ipForward, Count: added, Rules: rules, Native: native,
		Persist: persist, Warnings: ensureWarnings(warnings),
	}
}

func (m *Manager) cleanupForward(ctx context.Context, binary, marker string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	_, _, _ = m.deleteIPTables(ctx, binary, marker, forwardChains)
}

// writeForwardGroup writes the DNAT and the optional FORWARD accept, then
// verifies both markers. Any partial write is rolled back by marker.
func (m *Manager) writeForwardGroup(ctx context.Context, binary, marker, comment string,
	norm AddForwardRequest) (int, []string, error) {
	rollback := func() { m.cleanupForward(ctx, binary, marker) }
	added := 0
	res, runErr := m.run(ctx, dnatArgv(binary, norm, comment)...)
	if runErr != nil || res.ExitCode != 0 {
		rollback()
		if runErr != nil {
			return 0, nil, coded(CodeApplyFailed,
				"执行 "+binary+" 失败："+runErr.Error())
		}
		return 0, nil, coded(CodeApplyFailed, "添加 DNAT 失败："+commandDetail(res))
	}
	added++
	if norm.ForwardRule {
		res, runErr = m.run(ctx, forwardAcceptArgv(binary, norm, comment)...)
		if runErr != nil || res.ExitCode != 0 {
			rollback()
			if runErr != nil {
				return 0, nil, coded(CodeApplyFailed,
					"执行 "+binary+" 失败："+runErr.Error())
			}
			return 0, nil, coded(CodeApplyFailed,
				"添加 FORWARD 放行失败："+commandDetail(res))
		}
		added++
	}
	verify, warnings, verifyErr := m.iptablesMarkerCount(ctx, binary, marker, forwardChains)
	if verifyErr != nil {
		rollback()
		return 0, warnings, verifyErr
	}
	if verify < added {
		rollback()
		return 0, warnings, codedf(CodeApplyFailed,
			"%s 添加后只找到 %d/%d 条标记规则，已清理本次写入", binary, verify, added)
	}
	return added, warnings, nil
}

func (m *Manager) readForwarding(ctx context.Context, family string) (bool, []string) {
	path := "/proc/sys/net/ipv4/ip_forward"
	if family == "ipv6" {
		path = "/proc/sys/net/ipv6/conf/all/forwarding"
	}
	raw, err := m.opts.Host.ReadFile(path)
	if err != nil {
		return false, []string{"无法读取 " + path + "：" + err.Error()}
	}
	value := strings.TrimSpace(string(raw))
	if value != "1" {
		return false, []string{path + "=" + value + "；转发不会生效，本版本不会自动修改"}
	}
	return true, nil
}

// DeleteForward removes the DNAT and its optional FORWARD accept by marker.
func (m *Manager) DeleteForward(ctx context.Context, id string) (DeleteResult, error) {
	return m.deleteGroup(ctx, id, false, forwardChains)
}
