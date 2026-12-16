package firewallrules

// The takeover planner. It reads one inventory, resolves the detected active
// backends and the explicit target, converts marked (and, only with include_all,
// unmarked) rules into the target's closed rule model, checks the SSH/panel
// guard and captures every involved backend. It performs no write; both preview
// and apply run it, and apply re-reads the host instead of trusting a preview.

import (
	"context"
	"strings"
	"time"

	"saopanel/internal/firewallinventory"
)

// plannedTakeover is one group the apply step will create.
type plannedTakeover struct {
	group     TakeoverGroup
	expansion expansion
	marker    string
	note      string
	source    string
}

// takeoverPlan is the shared preview/apply plan.
type takeoverPlan struct {
	m           *Manager
	req         TakeoverRequest
	inv         firewallinventory.Inventory
	current     TakeoverCurrent
	sources     []string
	target      string
	backends    []string
	active      bool
	groups      []plannedTakeover
	forwards    []TakeoverForward
	summary     TakeoverSummary
	guard       TakeoverGuard
	snapshots   []TakeoverSnapshot
	parts       []takeoverSnapshotPart
	assets      takeoverAssets
	persistence string
	blockers    []string
	warnings    []string
	now         time.Time
}

// buildTakeoverPlan reads the host and computes the whole answer without
// writing. capture=false is still read-only; it only skips the snapshot text
// retention a caller would not use.
func (m *Manager) buildTakeoverPlan(ctx context.Context, req TakeoverRequest) (*takeoverPlan, error) {
	target, err := normalizeTakeoverTarget(req.Target)
	if err != nil {
		return nil, err
	}
	ports, err := normalizeGuardPorts(req.GuardPorts)
	if err != nil {
		return nil, err
	}
	if m.opts.Inspect == nil {
		return nil, coded(CodeUnavailable, "防火墙清单服务未初始化，无法执行系统接管")
	}
	inv, err := m.opts.Inspect(ctx)
	if err != nil {
		return nil, coded(CodeInspectFailed, "读取防火墙清单失败："+err.Error())
	}
	plan := &takeoverPlan{
		m: m, req: TakeoverRequest{Target: target, IncludeAll: req.IncludeAll,
			GuardPorts: ports},
		inv: inv, target: target, current: takeoverCurrentOf(inv),
		summary: TakeoverSummary{}, guard: TakeoverGuard{Ports: ports, Missing: []int{}},
		snapshots: []TakeoverSnapshot{}, forwards: []TakeoverForward{},
		warnings: []string{}, blockers: []string{}, now: m.now(),
	}
	plan.sources = plan.current.Active
	if target == "" {
		plan.blockers = append(plan.blockers, "target_required")
		if inv.Conflict {
			plan.blockers = append(plan.blockers,
				"检测到多个活跃防火墙后端；系统接管必须显式指定目标后端")
		}
	} else {
		plan.backends = takeoverRuleBackends(target)
		plan.active = takeoverTargetActive(inv, target)
	}
	plan.checkTargetSupport(ctx)
	plan.checkSourceSupport()
	if target != "" {
		var err error
		plan.groups, plan.summary, plan.forwards, err =
			m.planMigration(inv, target, req.IncludeAll)
		if err != nil {
			return nil, err
		}
		plan.guard = m.evaluateTakeoverGuard(ctx, plan)
		if !plan.guard.OK {
			plan.blockers = append(plan.blockers, "guard_failed")
		}
		plan.persistence = takeoverPersistenceKind(target)
	}
	m.capturePlanSnapshots(ctx, plan)
	return plan, nil
}

// normalizeTakeoverTarget lower-cases the target and validates it. An empty
// target is a blocker for preview and a 422 for apply; it is never inferred.
func normalizeTakeoverTarget(raw string) (string, error) {
	target := strings.ToLower(strings.TrimSpace(raw))
	if target == "" {
		return "", nil
	}
	if !ValidTakeoverTarget(target) {
		return "", codedf(CodeArgsInvalid,
			"target 必须是 ufw、iptables、ip6tables、firewalld 或 nftables，收到 %q", raw)
	}
	return target, nil
}

// takeoverCurrentOf projects the inventory's verdict without inventing one.
func takeoverCurrentOf(inv firewallinventory.Inventory) TakeoverCurrent {
	active := make([]string, 0, len(inv.Backends))
	for _, backend := range inv.Backends {
		if backend.Active {
			active = append(active, backend.Name)
		}
	}
	return TakeoverCurrent{
		Mode: inv.Mode, Selected: inv.Selected, Suggested: inv.Suggested,
		ConfiguredMode: inv.ConfiguredMode, Conflict: inv.Conflict,
		Active: active, Conflicts: append([]firewallinventory.Conflict{}, inv.Conflicts...),
	}
}

// takeoverRuleBackends is the set of rule backends one target owns. Selecting
// iptables keeps both families: ip6tables is written through the same mode.
func takeoverRuleBackends(target string) []string {
	switch target {
	case "iptables":
		return []string{"iptables", "ip6tables"}
	case "ufw", "ip6tables", "firewalld", "nftables":
		return []string{target}
	}
	return nil
}

func takeoverTargetActive(inv firewallinventory.Inventory, target string) bool {
	for _, backend := range inv.Backends {
		if !backend.Active {
			continue
		}
		if backend.Name == target {
			return true
		}
		if target == "iptables" && backend.Name == "ip6tables" {
			return true
		}
	}
	return false
}

// checkTargetSupport records why an explicit target cannot be driven on this
// host. A blocker makes preview Supported=false and apply fail before writes.
func (p *takeoverPlan) checkTargetSupport(ctx context.Context) {
	m := p.m
	switch {
	case p.target == "":
		return
	case p.target == "ufw":
		if !m.hasBinary("ufw") {
			p.blockers = append(p.blockers, "target_unavailable: 主机没有安装 ufw")
			return
		}
		if _, err := m.ensureUFW(ctx); err != nil {
			p.blockers = append(p.blockers, "target_unavailable: "+err.Error())
		}
	case p.target == "iptables":
		if !m.hasBinary("iptables") {
			p.blockers = append(p.blockers, "target_unavailable: 主机没有安装 iptables")
		}
		if !m.hasBinary("ip6tables") {
			p.warnings = append(p.warnings,
				"主机没有安装 ip6tables；目标 iptables 只能写入 IPv4 规则")
		}
	case p.target == "ip6tables":
		if !m.hasBinary("ip6tables") {
			p.blockers = append(p.blockers, "target_unavailable: 主机没有安装 ip6tables")
		}
	case p.target == "firewalld":
		p.checkFirewalldTarget(ctx)
	case p.target == "nftables":
		if !m.hasBinary("nft") {
			p.blockers = append(p.blockers, "target_unavailable: 主机没有安装 nftables（nft）")
		}
		if !m.hasBinary("systemctl") {
			p.blockers = append(p.blockers,
				"target_unavailable: 主机没有 systemctl，无法启停 nftables 服务")
		}
	}
}

func (p *takeoverPlan) checkFirewalldTarget(ctx context.Context) {
	m := p.m
	if !m.hasBinary("firewall-cmd") {
		p.blockers = append(p.blockers,
			"target_unavailable: 主机没有安装 firewalld（firewall-cmd）")
		return
	}
	if !m.hasBinary("systemctl") {
		p.blockers = append(p.blockers,
			"target_unavailable: 主机没有 systemctl，无法启停 firewalld 服务")
	}
	res, err := m.run(ctx, firewalldVersionArgv()...)
	if err != nil {
		p.blockers = append(p.blockers, "target_unavailable: 无法读取 firewalld 版本："+err.Error())
		return
	}
	major, minor, ok := parseFirewalldVersion(res.Stdout)
	if res.ExitCode != 0 || !ok {
		p.blockers = append(p.blockers,
			"target_unavailable: 无法确认 firewalld 版本；需要 >= 0.9 才能承载标记策略")
		return
	}
	if major < firewalldMinMajor || (major == firewalldMinMajor && minor < firewalldMinMinor) {
		p.blockers = append(p.blockers,
			"target_unavailable: firewalld 版本过旧；需要 >= 0.9 才能承载标记策略")
	}
}

// checkSourceSupport refuses a plan whose active daemon source cannot be
// stopped because the service manager is missing.
func (p *takeoverPlan) checkSourceSupport() {
	for _, source := range p.sources {
		if (source == "firewalld" || source == "nftables") &&
			!p.m.hasBinary("systemctl") {
			p.blockers = append(p.blockers,
				"target_unavailable: 主机没有 systemctl，无法停用当前后端 "+source)
		}
	}
}

func takeoverPersistenceKind(target string) string {
	switch target {
	case "ufw", "firewalld":
		return "native"
	case "nftables":
		return "fragment"
	}
	return "save"
}

// preview assembles the read-only answer from the plan.
func (p *takeoverPlan) preview() TakeoverPreviewResult {
	result := TakeoverPreviewResult{
		SchemaVersion: SchemaVersion, GeneratedAt: p.now,
		Target: p.target, Current: p.current,
		SourceBackends: append([]string{}, p.sources...),
		TargetBackend:  p.target, TargetActive: p.active,
		Conflicts: append([]firewallinventory.Conflict{}, p.current.Conflicts...),
		Snapshots: append([]TakeoverSnapshot{}, p.snapshots...),
		Groups:    []TakeoverGroup{}, Forwards: append([]TakeoverForward{}, p.forwards...),
		Summary: p.summary, Guard: p.guard, Persistence: p.persistence,
		Blockers: append([]string{}, p.blockers...),
		Warnings: append([]string{}, p.warnings...),
	}
	for _, planned := range p.groups {
		result.Groups = append(result.Groups, planned.group)
	}
	result.SnapshotTotalBytes = snapshotTotal(p.snapshots)
	result.Supported = p.target != "" && !hasBlocker(p.blockers, "target_unavailable")
	result.Valid = result.Supported && len(p.blockers) == 0
	return result
}

func snapshotTotal(parts []TakeoverSnapshot) int {
	total := 0
	for _, part := range parts {
		total += part.Bytes
	}
	return total
}

func hasBlocker(blockers []string, prefix string) bool {
	for _, blocker := range blockers {
		if blocker == prefix || strings.HasPrefix(blocker, prefix+":") {
			return true
		}
	}
	return false
}
