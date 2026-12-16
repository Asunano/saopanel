package firewallrules

// Host actions of a takeover: persistence, target enable, source disable,
// verification and the UFW pre-enable writer. Every command is a fixed argv the
// package allowlist names; no step flushes a table, changes a default policy or
// deletes a chain.

import (
	"context"
	"strings"
)

// startFirewalldTarget starts an inactive firewalld so permanent policy writes
// can run. The guard has already accepted its permanent zone configuration.
func (m *Manager) startFirewalldTarget(ctx context.Context, run *takeoverRun) error {
	if !m.hasBinary("systemctl") {
		return coded(CodeUnsupported, "主机没有 systemctl，无法启动 firewalld")
	}
	res, err := m.run(ctx, "systemctl", "enable", "--now", "firewalld")
	if err != nil || res.ExitCode != 0 {
		return coded(CodeApplyFailed, "启动 firewalld 失败："+commandDetail(res)+runError(err))
	}
	if err := m.firewalldRunning(ctx); err != nil {
		return coded(CodeApplyFailed, "firewalld 启动后未处于运行状态："+err.Error())
	}
	run.targetEnabled = true
	run.step("enable_target", "firewalld", true, "systemctl enable --now firewalld")
	return nil
}

func runError(err error) string {
	if err == nil {
		return ""
	}
	return "：" + err.Error()
}

// persistTakeover saves the target before any source is disabled. An unsaved
// target is a blocker: a reboot would then leave the host without the firewall
// that was supposed to replace the disabled one.
func (m *Manager) persistTakeover(ctx context.Context, run *takeoverRun) error {
	names := takeoverPersistenceNames(run)
	merged, warnings := PersistResult{}, []string{}
	first := true
	for _, name := range names {
		res, warn := m.persist(ctx, name)
		warnings = append(warnings, warn...)
		merged = mergePersist(merged, res, first)
		first = false
		if res.Path != "" && (res.Tool == "iptables-save" || res.Tool == "ip6tables-save") {
			run.persistDirect[name] = true
		}
	}
	if merged.Attempted {
		m.recordPersist(strings.Join(names, "+"), merged)
	}
	run.persist, run.persistNames = merged, names
	run.warnings = append(run.warnings, warnings...)
	if !merged.Attempted || !merged.Saved {
		return coded(CodePersistFailed,
			"目标后端规则已写入但未确认持久化；重启后可能失守，已中止接管")
	}
	run.step("persist", run.plan.target, true, "已保存目标后端规则："+
		strings.Join(names, "+"))
	return nil
}

func takeoverPersistenceNames(run *takeoverRun) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, group := range run.created {
		for _, name := range persistenceBackends(group.expansion) {
			add(name)
		}
	}
	if len(out) == 0 {
		for _, name := range takeoverDefaultPersistence(run.plan.target) {
			add(name)
		}
	}
	return out
}

func takeoverDefaultPersistence(target string) []string {
	if target == "iptables" {
		return []string{"iptables", "ip6tables"}
	}
	return []string{target}
}

// enableTakeoverTarget enables (or confirms) the target. iptables has no
// daemon: its existing rules and default policy are kept as they are.
func (m *Manager) enableTakeoverTarget(ctx context.Context, run *takeoverRun) error {
	switch run.plan.target {
	case "ufw":
		return m.enableUFWTarget(ctx, run)
	case "firewalld":
		return m.enableFirewalldTarget(ctx, run)
	case "nftables":
		return m.enableNFTTarget(ctx, run)
	case "iptables", "ip6tables":
		run.step("retain_target", run.plan.target, true,
			"目标没有守护进程；保留现有规则与默认策略，不执行 -P/-F")
		return nil
	}
	return coded(CodeUnsupported, "未知的目标后端")
}

func (m *Manager) enableUFWTarget(ctx context.Context, run *takeoverRun) error {
	if !m.hasBinary("ufw") {
		return coded(CodeUnsupported, "主机没有安装 ufw")
	}
	if err := m.guardUFW(ctx, run.plan.req.GuardPorts); err != nil {
		return err
	}
	res, err := m.run(ctx, "ufw", "--force", "enable")
	if err != nil || res.ExitCode != 0 {
		return coded(CodeApplyFailed, "启用 ufw 失败："+commandDetail(res)+runError(err))
	}
	active, err := m.ufwActive(ctx)
	if err != nil || !active {
		return coded(CodeApplyFailed, "启用后 ufw 仍未处于 active 状态")
	}
	if !run.plan.active {
		run.targetEnabled = true
	}
	run.step("enable_target", "ufw", true, "ufw --force enable")
	return nil
}

func (m *Manager) enableFirewalldTarget(ctx context.Context, run *takeoverRun) error {
	if !m.hasBinary("systemctl") {
		return coded(CodeUnsupported, "主机没有 systemctl，无法启用 firewalld")
	}
	if !run.targetEnabled {
		res, err := m.run(ctx, "systemctl", "enable", "--now", "firewalld")
		if err != nil || res.ExitCode != 0 {
			return coded(CodeApplyFailed, "启用 firewalld 失败："+commandDetail(res)+runError(err))
		}
	}
	if err := m.firewalldRunning(ctx); err != nil {
		return coded(CodeApplyFailed, "firewalld 未运行："+err.Error())
	}
	run.targetEnabled = !run.plan.active
	run.step("enable_target", "firewalld", true, "systemctl enable --now firewalld")
	return nil
}

func (m *Manager) enableNFTTarget(ctx context.Context, run *takeoverRun) error {
	if !m.hasBinary("systemctl") {
		return coded(CodeUnsupported, "主机没有 systemctl，无法启用 nftables")
	}
	res, err := m.run(ctx, "systemctl", "enable", "--now", "nftables")
	if err != nil || res.ExitCode != 0 {
		return coded(CodeApplyFailed, "启用 nftables 失败："+commandDetail(res)+runError(err))
	}
	if err := m.verifyTakeoverMarkers(ctx, run); err != nil {
		return coded(CodeApplyFailed,
			"nftables 服务启动后受管规则丢失（/etc/nftables.conf 可能未 include 片段）："+err.Error())
	}
	run.targetEnabled = !run.plan.active
	run.step("enable_target", "nftables", true, "systemctl enable --now nftables")
	return nil
}

// disableTakeoverSources turns off every backend that was active and is not
// part of the target. iptables has no daemon, so its rules are retained.
func (m *Manager) disableTakeoverSources(ctx context.Context, run *takeoverRun) error {
	targetSet := map[string]bool{}
	for _, name := range takeoverRuleBackends(run.plan.target) {
		targetSet[name] = true
	}
	for _, source := range run.plan.sources {
		if targetSet[source] {
			run.step("retain_source", source, true,
				source+" 属于目标后端；不执行停用")
			continue
		}
		if err := m.disableTakeoverSource(ctx, run, source); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) disableTakeoverSource(ctx context.Context, run *takeoverRun, source string) error {
	switch source {
	case "ufw":
		if err := m.runUnit(ctx, "ufw", "disable"); err != nil {
			return err
		}
		active, err := m.ufwActive(ctx)
		if err != nil || active {
			return coded(CodeApplyFailed, "停用后 ufw 仍为 active")
		}
	case "firewalld":
		if err := m.runUnit(ctx, "systemctl", "disable", "--now", "firewalld"); err != nil {
			return err
		}
		if err := m.firewalldRunning(ctx); err == nil {
			return coded(CodeApplyFailed, "停用后 firewalld 仍在运行")
		}
	case "nftables":
		if err := m.runUnit(ctx, "systemctl", "disable", "--now", "nftables"); err != nil {
			return err
		}
		active, err := m.systemctlActive(ctx, "nftables")
		if err != nil || active {
			return coded(CodeApplyFailed, "停用后 nftables 服务仍为 active")
		}
	case "iptables", "ip6tables":
		run.step("retain_source", source, true,
			"iptables 没有守护进程；保留现有规则与默认策略")
		return nil
	default:
		return codedf(CodeUnsupported, "未知的源后端 %s", source)
	}
	run.disabledSources = append(run.disabledSources, source)
	run.step("disable_source", source, true, "已停用 "+source)
	return nil
}

func (m *Manager) runUnit(ctx context.Context, argv ...string) error {
	res, err := m.run(ctx, argv...)
	if err != nil {
		return coded(CodeApplyFailed, "执行 "+strings.Join(argv, " ")+" 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeApplyFailed, "执行 "+strings.Join(argv, " ")+" 失败："+commandDetail(res))
	}
	return nil
}

// verifyTakeover re-reads what the apply just changed. A mismatch is a failure,
// not a warning.
func (m *Manager) verifyTakeover(ctx context.Context, run *takeoverRun) error {
	switch run.plan.target {
	case "ufw":
		active, err := m.ufwActive(ctx)
		if err != nil || !active {
			return coded(CodeApplyFailed, "验证失败：ufw 未启用")
		}
	case "firewalld":
		if err := m.firewalldRunning(ctx); err != nil {
			return coded(CodeApplyFailed, "验证失败："+err.Error())
		}
	case "nftables":
		active, err := m.systemctlActive(ctx, "nftables")
		if err != nil || !active {
			return coded(CodeApplyFailed, "验证失败：nftables 服务未启用")
		}
	}
	if err := m.verifyTakeoverMarkers(ctx, run); err != nil {
		return err
	}
	for _, source := range run.disabledSources {
		if err := m.verifySourceDisabled(ctx, source); err != nil {
			return err
		}
	}
	run.step("verify", run.plan.target, true, "目标已启用、受管规则存在、源后端已停用")
	return nil
}

func (m *Manager) verifyTakeoverMarkers(ctx context.Context, run *takeoverRun) error {
	for _, group := range run.created {
		exists, err := m.takeoverMarkerExists(ctx, group.expansion, group.marker)
		if err != nil {
			return err
		}
		if !exists {
			return coded(CodeApplyFailed, "验证失败：目标后端缺少 "+group.marker)
		}
	}
	return nil
}

func (m *Manager) verifySourceDisabled(ctx context.Context, source string) error {
	switch source {
	case "ufw":
		if active, err := m.ufwActive(ctx); err != nil || active {
			return coded(CodeApplyFailed, "验证失败：ufw 仍为 active")
		}
	case "firewalld":
		if err := m.firewalldRunning(ctx); err == nil {
			return coded(CodeApplyFailed, "验证失败：firewalld 仍在运行")
		}
	case "nftables":
		if active, err := m.systemctlActive(ctx, "nftables"); err != nil || active {
			return coded(CodeApplyFailed, "验证失败：nftables 仍为 active")
		}
	}
	return nil
}

func (m *Manager) systemctlActive(ctx context.Context, unit string) (bool, error) {
	res, err := m.run(ctx, "systemctl", "is-active", unit)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "active", nil
}

// addTakeoverUFW writes a group while UFW may still be inactive, which the
// normal addUFW path refuses. This is the one place a takeover pre-configures
// UFW: it is what lets the target be enabled with its SSH/panel rules already
// present. Verification uses `ufw status numbered` when active and
// `ufw show added` while inactive.
func (m *Manager) addTakeoverUFW(ctx context.Context, e expansion, marker string) ([]string, error) {
	if _, err := m.ensureUFW(ctx); err != nil {
		return nil, err
	}
	comment := commentFor(marker, e.note)
	for _, target := range e.targets {
		res, err := m.run(ctx, ufwAddArgv(target, comment)...)
		if err != nil || res.ExitCode != 0 {
			m.cleanupTakeoverUFW(ctx, marker)
			return nil, coded(CodeApplyFailed,
				"写入 UFW 预配置规则失败："+commandDetail(res)+runError(err))
		}
	}
	if err := m.verifyTakeoverUFWGroup(ctx, marker, len(e.targets)); err != nil {
		m.cleanupTakeoverUFW(ctx, marker)
		return nil, err
	}
	return nil, nil
}

func (m *Manager) verifyTakeoverUFWGroup(ctx context.Context, marker string, want int) error {
	active, err := m.ufwActive(ctx)
	if err != nil {
		return err
	}
	if active {
		numbers, _, err := m.ufwNumbers(ctx, marker)
		if err != nil {
			return err
		}
		if len(numbers) < want {
			return codedf(CodeApplyFailed,
				"UFW 只找到 %d/%d 条标记规则", len(numbers), want)
		}
		return nil
	}
	count, err := m.ufwAddedMarkerCount(ctx, marker)
	if err != nil {
		return err
	}
	if count < want {
		return codedf(CodeApplyFailed,
			"UFW 预配置只找到 %d/%d 条标记规则", count, want)
	}
	return nil
}

func (m *Manager) ufwAddedMarkerCount(ctx context.Context, marker string) (int, error) {
	res, err := m.run(ctx, "ufw", "show", "added")
	if err != nil {
		return 0, coded(CodeInspectFailed, "执行 ufw show added 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return 0, coded(CodeInspectFailed,
			"ufw show added 返回非零状态："+commandDetail(res))
	}
	return strings.Count(res.Stdout, marker), nil
}

func (m *Manager) cleanupTakeoverUFW(ctx context.Context, marker string) {
	active, err := m.ufwActive(ctx)
	if err == nil && active {
		m.cleanupUFW(ctx, marker)
	}
}
