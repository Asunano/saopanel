package firewallrules

// firewalld write support uses one dedicated policy per managed group. The
// policy name is the marker because firewalld's rich language has no comment
// attribute and zones cannot filter host output. The policy target is CONTINUE
// and its symbolic zones are HOST/ANY, so unmatched traffic keeps following the
// existing zone pipeline. No zone, default zone, interface or default target is
// changed, and firewalld < 0.9 (the first policy release) returns a coded
// unsupported answer instead of a deprecated direct-rule fallback.

import (
	"context"
	"strings"
	"time"
)

const (
	firewalldMinMajor = 0
	firewalldMinMinor = 9
)

func (m *Manager) firewalldPolicy(id string) string { return firewalldPolicyName(id) }

// ensureFirewalld checks the binary, the policy-capable version and the daemon
// state. It never starts firewalld.
func (m *Manager) ensureFirewalld(ctx context.Context) error {
	if !m.hasBinary("firewall-cmd") {
		return coded(CodeUnsupported, "主机没有安装 firewalld（firewall-cmd）")
	}
	res, err := m.run(ctx, firewalldVersionArgv()...)
	if err != nil {
		return coded(CodeUnavailable, "执行 firewall-cmd --version 失败："+err.Error())
	}
	major, minor, ok := parseFirewalldVersion(res.Stdout)
	if res.ExitCode != 0 || !ok {
		return coded(CodeUnsupported,
			"无法确认 firewalld 版本；需要 firewalld >= 2.0 才能安全写入带标记的策略")
	}
	if major < firewalldMinMajor || (major == firewalldMinMajor && minor < firewalldMinMinor) {
		return codedf(CodeUnsupported,
			"firewalld %d.%d 不支持本版本的写入：rich rule 没有 comment 字段，策略对象才能承载标记；需要 firewalld >= 0.9",
			major, minor)
	}
	return m.firewalldRunning(ctx)
}

func (m *Manager) firewalldRunning(ctx context.Context) error {
	res, err := m.run(ctx, firewalldStateArgv()...)
	if err != nil {
		return coded(CodeInspectFailed, "执行 firewall-cmd --state 失败："+err.Error())
	}
	if res.ExitCode != 0 || !strings.EqualFold(strings.TrimSpace(res.Stdout), "running") {
		return coded(CodeUnsupported, "firewalld 没有运行；本版本不会代为启动")
	}
	return nil
}

func (m *Manager) firewalldPolicies(ctx context.Context) ([]firewalldPolicy, error) {
	res, err := m.run(ctx, firewalldListPoliciesArgv()...)
	if err != nil {
		return nil, coded(CodeInspectFailed,
			"执行 firewall-cmd --list-all-policies 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return nil, coded(CodeInspectFailed,
			"firewall-cmd --list-all-policies 返回非零状态："+commandDetail(res))
	}
	return parseFirewalldPolicies(res.Stdout), nil
}

// firewalldMarkerExists reports whether the policy named by marker is present
// in the permanent configuration.
func (m *Manager) firewalldMarkerExists(ctx context.Context, marker string) (bool, error) {
	if !m.hasBinary("firewall-cmd") {
		return false, nil
	}
	if err := m.firewalldRunning(ctx); err != nil {
		return false, nil
	}
	policies, err := m.firewalldPolicies(ctx)
	if err != nil {
		return false, err
	}
	_, found := findFirewalldPolicy(policies, firewalldPolicyPrefix+strings.TrimPrefix(marker, MarkerPrefix))
	return found, nil
}

// addFirewalld creates the policy and every rich rule, then makes the
// permanent configuration live with one reload. Any failure deletes the policy
// again so a half-written group never survives.
func (m *Manager) addFirewalld(ctx context.Context, e expansion, id string) (PersistResult, []string, error) {
	if err := m.ensureFirewalld(ctx); err != nil {
		return PersistResult{}, nil, err
	}
	name := m.firewalldPolicy(id)
	policies, err := m.firewalldPolicies(ctx)
	if err != nil {
		return PersistResult{}, nil, err
	}
	if _, found := findFirewalldPolicy(policies, name); found {
		return PersistResult{}, nil, coded(CodeExists, "相同规则标识已存在于 firewalld")
	}
	if err := m.runFirewalld(ctx, firewalldCreatePolicyArgv(name)); err != nil {
		return PersistResult{}, nil, err
	}
	warnings, err := m.writeFirewalldPolicy(ctx, e, id, name)
	if err != nil {
		m.rollbackFirewalld(ctx, name)
		return PersistResult{}, warnings, err
	}
	return PersistResult{
		Attempted: true, Saved: true, Tool: "firewall-cmd",
		Detail: "永久配置 + firewall-cmd --reload",
	}, warnings, nil
}

func (m *Manager) writeFirewalldPolicy(ctx context.Context, e expansion, id, name string) ([]string, error) {
	var warnings []string
	steps := [][]string{firewalldTargetArgv(name), firewalldPriorityArgv(name)}
	if res, err := m.run(ctx, firewalldDescriptionArgv(name, firewalldDescription(id, e.note))...); err != nil || res.ExitCode != 0 {
		warnings = append(warnings,
			"firewalld 未接受策略描述；note 只保留在面板响应中，主机上只有策略名标记")
	}
	ingress, egress := firewalldZones(e.direction)
	steps = append(steps, firewalldZoneArgv(name, ingress, egress)...)
	for _, target := range e.targets {
		steps = append(steps, firewalldRichArgv(name, firewalldRichRule(target), false))
	}
	for _, argv := range steps {
		if err := m.runFirewalld(ctx, argv); err != nil {
			return warnings, err
		}
	}
	if err := m.runFirewalld(ctx, firewalldCheckConfigArgv()); err != nil {
		return warnings, err
	}
	if err := m.runFirewalld(ctx, firewalldReloadArgv()); err != nil {
		return warnings, err
	}
	return warnings, m.verifyFirewalldRuntime(ctx, name, len(e.targets))
}

func (m *Manager) verifyFirewalldRuntime(ctx context.Context, name string, want int) error {
	info, err := m.run(ctx, firewalldInfoPolicyArgv(name)...)
	if err != nil {
		return coded(CodeInspectFailed, "读取 firewalld 策略状态失败："+err.Error())
	}
	if info.ExitCode != 0 {
		return coded(CodeInspectFailed,
			"读取 firewalld 策略状态失败："+commandDetail(info))
	}
	first, _, _ := strings.Cut(info.Stdout, "\n")
	if !strings.Contains(first, "(active)") {
		return codedf(CodeApplyFailed,
			"firewalld reload 后策略 %s 未处于 active 状态", name)
	}
	rules, err := m.firewalldRichRules(ctx, name, false)
	if err != nil {
		return err
	}
	if len(rules) != want {
		return codedf(CodeApplyFailed,
			"firewalld reload 后策略 %s 有 %d/%d 条规则", name, len(rules), want)
	}
	if !richRulesAllMine(rules) {
		return codedf(CodeApplyFailed,
			"firewalld 策略 %s 含有本包不认识的 rich rule；已拒绝继续", name)
	}
	return nil
}

func (m *Manager) firewalldRichRules(ctx context.Context, name string, permanent bool) ([]string, error) {
	res, err := m.run(ctx, firewalldListRichArgv(name, permanent)...)
	if err != nil {
		return nil, coded(CodeInspectFailed, "读取 firewalld 策略规则失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return nil, coded(CodeInspectFailed,
			"读取 firewalld 策略规则失败："+commandDetail(res))
	}
	return splitRichRules(res.Stdout), nil
}

func (m *Manager) runFirewalld(ctx context.Context, argv []string) error {
	res, err := m.run(ctx, argv...)
	if err != nil {
		return coded(CodeApplyFailed, "执行 "+argv[0]+" 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeApplyFailed, argv[0]+" 失败："+commandDetail(res))
	}
	return nil
}

// deleteFirewalld removes exactly the policy whose name is the marker. It
// refuses to delete a policy that contains a rich rule this package did not
// write; a name collision must not silently destroy someone else's rule.
func (m *Manager) deleteFirewalld(ctx context.Context, id string) (int, []string, error) {
	if !m.hasBinary("firewall-cmd") {
		return 0, nil, nil
	}
	if err := m.firewalldRunning(ctx); err != nil {
		return 0, []string{"firewalld 未运行，已跳过其策略扫描；未删除其永久配置"}, nil
	}
	name := m.firewalldPolicy(id)
	policies, err := m.firewalldPolicies(ctx)
	if err != nil {
		return 0, nil, err
	}
	if _, found := findFirewalldPolicy(policies, name); !found {
		return 0, nil, nil
	}
	rules, err := m.firewalldRichRules(ctx, name, true)
	if err != nil {
		return 0, nil, err
	}
	if !richRulesAllMine(rules) {
		return 0, nil, codedf(CodeApplyFailed,
			"firewalld 策略 %s 含有本包不认识的 rich rule；拒绝删除", name)
	}
	if err := m.runFirewalld(ctx, firewalldDeletePolicyArgv(name)); err != nil {
		return 0, nil, err
	}
	if err := m.runFirewalld(ctx, firewalldCheckConfigArgv()); err != nil {
		return 0, nil, err
	}
	if err := m.runFirewalld(ctx, firewalldReloadArgv()); err != nil {
		return 0, nil, err
	}
	after, err := m.firewalldPolicies(ctx)
	if err != nil {
		return 0, nil, err
	}
	if _, found := findFirewalldPolicy(after, name); found {
		return 0, nil, codedf(CodeApplyFailed,
			"firewalld 删除后仍存在策略 %s", name)
	}
	if len(rules) == 0 {
		return 1, nil, nil
	}
	return len(rules), nil, nil
}

func (m *Manager) rollbackFirewalld(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	_ = m.runFirewalld(ctx, firewalldDeletePolicyArgv(name))
	_ = m.runFirewalld(ctx, firewalldReloadArgv())
}

func (m *Manager) persistFirewalld(ctx context.Context) (PersistResult, []string) {
	out := PersistResult{Attempted: true, Tool: "firewall-cmd"}
	if !m.hasBinary("firewall-cmd") {
		out.Detail = "主机没有安装 firewalld"
		return out, []string{"firewalld 不存在，无法确认持久化"}
	}
	if err := m.firewalldRunning(ctx); err != nil {
		out.Detail = err.Error()
		return out, []string{"firewalld 未运行；永久配置未生效"}
	}
	out.Saved = true
	out.Detail = "firewalld 自身持久化：--permanent 配置 + reload"
	return out, nil
}
