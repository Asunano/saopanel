package firewallrules

// Takeover orchestration. Preview is read-only. Apply snapshots every involved
// backend, starts an inactive daemon target only after the guard, migrates the
// marked rules, persists them, enables the target, disables the previous
// backends and verifies the result. The first failure rolls the whole change
// back and the response names exactly what could not be undone.

import (
	"context"
	"strconv"
	"strings"
)

// takeoverRun is the mutable state rollback needs.
type takeoverRun struct {
	plan            *takeoverPlan
	created         []plannedTakeover
	skipped         int
	steps           []TakeoverStep
	targetEnabled   bool
	disabledSources []string
	persist         PersistResult
	persistNames    []string
	persistDirect   map[string]bool
	previousMode    string
	warnings        []string
}

// PreviewTakeover answers POST /v1/firewall/takeover/preview.
func (m *Manager) PreviewTakeover(ctx context.Context, req TakeoverRequest) (TakeoverPreviewResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return TakeoverPreviewResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	plan, err := m.buildTakeoverPlan(ctx, req)
	if err != nil {
		return TakeoverPreviewResult{}, err
	}
	return plan.preview(), nil
}

// Takeover answers POST /v1/firewall/takeover.
func (m *Manager) Takeover(ctx context.Context, req TakeoverRequest) (TakeoverResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return TakeoverResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	target, err := normalizeTakeoverTarget(req.Target)
	if err != nil {
		return TakeoverResult{}, err
	}
	if target == "" {
		return TakeoverResult{}, coded(CodeTargetRequired,
			"系统接管必须显式指定目标后端；检测到多个活跃后端时不会自动选择")
	}
	if strings.TrimSpace(req.Confirm) != TakeoverPhrase(target) {
		return TakeoverResult{}, codedf(CodeArgsInvalid,
			"confirm 必须精确重复 %q", TakeoverPhrase(target))
	}
	if m.opts.SetMode == nil {
		return TakeoverResult{}, coded(CodeUnavailable,
			"管理后端状态存储未初始化，无法记录接管结果")
	}
	req.Target = target
	plan, err := m.buildTakeoverPlan(ctx, req)
	if err != nil {
		return TakeoverResult{}, err
	}
	if err := takeoverPlanError(plan); err != nil {
		return TakeoverResult{}, err
	}
	return m.runTakeover(ctx, plan)
}

// takeoverPlanError maps the plan's blockers onto the honest failure code.
func takeoverPlanError(plan *takeoverPlan) error {
	for _, blocker := range plan.blockers {
		switch {
		case blocker == "target_required":
			return coded(CodeTargetRequired, "系统接管必须显式指定目标后端")
		case strings.HasPrefix(blocker, "target_unavailable:"):
			return coded(CodeUnsupported, strings.TrimSpace(
				strings.TrimPrefix(blocker, "target_unavailable:")))
		case strings.HasPrefix(blocker, "snapshot_unavailable:"):
			return coded(CodeSnapshotFailed, strings.TrimSpace(
				strings.TrimPrefix(blocker, "snapshot_unavailable:")))
		case blocker == "guard_failed":
			return coded(CodeGuardFailed, plan.guard.Detail)
		}
	}
	return nil
}

func (m *Manager) runTakeover(ctx context.Context, plan *takeoverPlan) (TakeoverResult, error) {
	run := &takeoverRun{plan: plan, persistDirect: map[string]bool{},
		warnings: append([]string{}, plan.warnings...)}
	if err := m.saveTakeoverSnapshots(ctx, plan); err != nil {
		return TakeoverResult{}, err
	}
	if plan.target == "firewalld" && !plan.active {
		if err := m.startFirewalldTarget(ctx, run); err != nil {
			return m.failTakeover(ctx, run, CodeTakeoverFailed, err)
		}
	}
	if err := m.migrateTakeoverGroups(ctx, run); err != nil {
		return m.failTakeover(ctx, run, CodeTakeoverFailed, err)
	}
	if err := m.persistOrEnable(ctx, run); err != nil {
		return m.failTakeover(ctx, run, CodeTakeoverFailed, err)
	}
	if err := m.disableTakeoverSources(ctx, run); err != nil {
		return m.failTakeover(ctx, run, CodeTakeoverFailed, err)
	}
	if err := m.verifyTakeover(ctx, run); err != nil {
		return m.failTakeover(ctx, run, CodeTakeoverFailed, err)
	}
	previous, err := m.opts.SetMode(plan.target)
	if err != nil {
		return m.failTakeover(ctx, run, CodeStateFailed,
			coded(CodeStateFailed, "接管已生效，但保存管理后端失败："+err.Error()))
	}
	run.previousMode = previous
	return m.takeoverResult(run), nil
}

// persistOrEnable orders the two steps so UFW can be persisted only while it
// is active; every other target persists before it is enabled.
func (m *Manager) persistOrEnable(ctx context.Context, run *takeoverRun) error {
	if run.plan.target == "ufw" {
		if err := m.enableTakeoverTarget(ctx, run); err != nil {
			return err
		}
		return m.persistTakeover(ctx, run)
	}
	if err := m.persistTakeover(ctx, run); err != nil {
		return err
	}
	return m.enableTakeoverTarget(ctx, run)
}

func (m *Manager) saveTakeoverSnapshots(ctx context.Context, plan *takeoverPlan) error {
	if len(plan.parts) == 0 {
		return coded(CodeSnapshotFailed, "没有任何后端快照；拒绝执行系统接管")
	}
	if m.opts.SaveSnapshot == nil {
		return coded(CodeUnavailable, "快照存储未初始化；拒绝执行系统接管")
	}
	for _, part := range plan.parts {
		path, err := m.opts.SaveSnapshot("takeover-"+plan.target+"-"+part.backend, part.data)
		if err != nil {
			return coded(CodeSnapshotFailed,
				"保存 "+part.backend+" 快照失败："+err.Error())
		}
		setTakeoverSnapshotPath(plan, part.backend, part.kind, path)
	}
	return nil
}

func setTakeoverSnapshotPath(plan *takeoverPlan, backend, kind, path string) {
	for i := range plan.snapshots {
		if plan.snapshots[i].Backend == backend && plan.snapshots[i].Kind == kind {
			plan.snapshots[i].Path = path
			return
		}
	}
}

func (m *Manager) failTakeover(ctx context.Context, run *takeoverRun, code string,
	cause error) (TakeoverResult, error) {
	rollback := m.rollbackTakeover(ctx, run)
	detail := "系统接管失败：" + cause.Error()
	if rollback.Attempted {
		if rollback.OK {
			detail += "；已回滚"
		} else {
			detail += "；回滚未完全成功：" + rollback.Detail
		}
	}
	result := m.takeoverResult(run)
	result.Rollback = rollback
	return result, coded(code, detail)
}

// takeoverResult projects the completed run. Current is the pre-change
// verdict; the response never pretends the inventory was read after the write.
func (m *Manager) takeoverResult(run *takeoverRun) TakeoverResult {
	plan := run.plan
	created := make([]string, 0, len(run.created))
	for _, group := range run.created {
		created = append(created, group.marker)
	}
	changed := len(run.created) > 0 || len(run.disabledSources) > 0 || run.targetEnabled
	return TakeoverResult{
		SchemaVersion: SchemaVersion, Target: plan.target,
		PreviousMode: run.previousMode, Mode: plan.target, Changed: changed,
		Current: plan.current, Snapshots: append([]TakeoverSnapshot{}, plan.snapshots...),
		SnapshotTotalBytes: snapshotTotal(plan.snapshots),
		Summary:            plan.summary, Created: created, Skipped: run.skipped,
		Persist: run.persist, Steps: append([]TakeoverStep{}, run.steps...),
		Rollback: TakeoverRollback{Steps: []TakeoverStep{}}, Warnings: run.warnings,
	}
}

func (run *takeoverRun) step(step, backend string, ok bool, detail string) {
	run.steps = append(run.steps, TakeoverStep{Step: step, Backend: backend,
		OK: ok, Detail: detail})
	if !ok {
		run.warnings = append(run.warnings, detail)
	}
}

// migrateTakeoverGroups writes every migrate group and re-checks the marker so
// a retry after a partial run never creates a duplicate.
func (m *Manager) migrateTakeoverGroups(ctx context.Context, run *takeoverRun) error {
	for _, group := range run.plan.groups {
		if group.group.Outcome != "migrate" {
			continue
		}
		exists, err := m.takeoverMarkerExists(ctx, group.expansion, group.marker)
		if err != nil {
			return err
		}
		if exists {
			run.skipped++
			run.step("skip_exists", group.group.Backend, true,
				group.marker+" 已存在于目标后端")
			continue
		}
		warnings, err := m.writeTakeoverGroup(ctx, group)
		if err != nil {
			return err
		}
		run.warnings = append(run.warnings, warnings...)
		run.created = append(run.created, group)
		id := strings.TrimPrefix(group.marker, MarkerPrefix)
		metaWarnings := m.recordRuleMeta(group.marker, id, group.group.Backend,
			group.note, run.plan.now)
		run.warnings = append(run.warnings, metaWarnings...)
		run.step("migrate", group.group.Backend, true,
			group.marker+" 写入 "+strconv.Itoa(group.group.Count)+" 条规则")
	}
	return nil
}

func (m *Manager) writeTakeoverGroup(ctx context.Context, group plannedTakeover) ([]string, error) {
	if group.expansion.useUFW {
		return m.addTakeoverUFW(ctx, group.expansion, group.marker)
	}
	return m.writeRuleGroup(ctx, group.expansion, group.marker)
}

func (m *Manager) takeoverMarkerExists(ctx context.Context, e expansion, marker string) (bool, error) {
	if e.useUFW {
		active, err := m.ufwActive(ctx)
		if err != nil {
			return false, err
		}
		if active {
			numbers, _, err := m.ufwNumbers(ctx, marker)
			return len(numbers) > 0, err
		}
		count, err := m.ufwAddedMarkerCount(ctx, marker)
		return count > 0, err
	}
	return m.markerExists(ctx, e, marker)
}
