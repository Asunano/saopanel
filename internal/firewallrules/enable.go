package firewallrules

// P13-3 firewall enable/disable. UFW is the only backend this build can switch:
// enabling or disabling it is exactly `ufw --force enable` / `ufw disable`, with
// a snapshot first and an SSH/panel guard before an inactive UFW is enabled.
//
// iptables enable/disable is deliberately unsupported. Switching the default
// INPUT policy is the operation most likely to lock an operator out, and this
// phase must not change a default policy. The answer is a clear code, never a
// silent no-op and never a fake success.

import (
	"context"
	"strings"
	"time"
)

const maxGuardPorts = 8

// Enable answers POST /v1/firewall/enable.
func (m *Manager) Enable(ctx context.Context, req ToggleRequest) (ToggleResult, error) {
	return m.toggle(ctx, req, true)
}

// Disable answers POST /v1/firewall/disable.
func (m *Manager) Disable(ctx context.Context, req ToggleRequest) (ToggleResult, error) {
	return m.toggle(ctx, req, false)
}

func (m *Manager) toggle(ctx context.Context, req ToggleRequest, enable bool) (ToggleResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return ToggleResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	backend, err := m.effectiveBackend(req.Backend)
	if err != nil {
		return ToggleResult{}, err
	}
	if backend != "ufw" {
		return ToggleResult{}, codedf(CodeUnsupported,
			"本版本不支持启用/停用 %s：第一阶段不修改默认策略，避免锁死 SSH 或面板；请只在 UFW 后端操作", backend)
	}
	guardPorts, err := normalizeGuardPorts(req.GuardPorts)
	if err != nil {
		return ToggleResult{}, err
	}
	if !m.hasBinary("ufw") {
		return ToggleResult{}, coded(CodeUnsupported, "主机没有安装 ufw")
	}
	wasActive, err := m.ensureUFW(ctx)
	if err != nil {
		return ToggleResult{}, err
	}
	snapshot, snapErr := m.ufwSnapshot(ctx)
	if snapErr != nil {
		return ToggleResult{}, snapErr
	}
	if enable && !wasActive {
		if err := m.guardUFW(ctx, guardPorts); err != nil {
			return ToggleResult{}, err
		}
	}
	result := ToggleResult{
		SchemaVersion: SchemaVersion, Backend: backend, Action: actionWord(enable),
		WasEnabled: wasActive, GuardPorts: guardPorts,
		Snapshot: snapshot, Rollback: Rollback{}, Warnings: []string{},
	}
	if enable {
		result.Enabled = true
		result.Changed = !wasActive
		result.SnapshotPath, result.Warnings = m.snapshot("ufw-enable", snapshot)
	} else {
		result.Enabled = false
		result.Changed = wasActive
		result.SnapshotPath, result.Warnings = m.snapshot("ufw-disable", snapshot)
	}
	if result.Changed {
		if err := m.switchUFW(ctx, enable, &result); err != nil {
			return ToggleResult{}, err
		}
	}
	result.Warnings = append(result.Warnings, toggleWarning(enable)...)
	return result, nil
}

func actionWord(enable bool) string {
	if enable {
		return "enable"
	}
	return "disable"
}

func toggleWarning(enable bool) []string {
	if enable {
		return []string{"已启用 UFW；本操作不会停用或接管 iptables/firewalld/nftables"}
	}
	return []string{"已停用 UFW；已保存的 UFW 规则保留，本操作不启用其他防火墙后端"}
}

// switchUFW runs the one fixed command and verifies the resulting status. An
// enable that leaves UFW inactive is rolled back only when UFW was inactive
// before the call; a failed idempotent enable must not disable a working host.
func (m *Manager) switchUFW(ctx context.Context, enable bool, result *ToggleResult) error {
	argv := []string{"ufw", "disable"}
	wantActive := false
	if enable {
		argv = []string{"ufw", "--force", "enable"}
		wantActive = true
	}
	res, err := m.run(ctx, argv...)
	if err != nil || res.ExitCode != 0 {
		return m.switchFailure(ctx, argv, res, err, enable, result)
	}
	active, err := m.ufwActive(ctx)
	if err == nil && active == wantActive {
		return nil
	}
	detail := "ufw 状态未达到预期"
	if err != nil {
		detail = err.Error()
	}
	if enable && !result.WasEnabled {
		rollback := m.runDisableRollback(ctx)
		result.Rollback = rollback
		if rollback.OK {
			detail += "；已回滚为停用"
		} else {
			detail += "；回滚失败，请立即检查 ufw 状态"
		}
	}
	return coded(CodeApplyFailed, detail)
}

// switchFailure reports a failed enable/disable and, when an inactive host was
// being enabled, tries the inverse command. A timeout may still have changed
// the kernel, so the rollback is attempted on transport errors too.
func (m *Manager) switchFailure(ctx context.Context, argv []string, res ExecResult,
	runErr error, enable bool, result *ToggleResult) error {
	detail := "执行 " + strings.Join(argv, " ") + " 失败"
	if runErr != nil {
		detail += "：" + runErr.Error()
	} else {
		detail += "：" + commandDetail(res)
	}
	if enable && !result.WasEnabled {
		rollback := m.runDisableRollback(ctx)
		result.Rollback = rollback
		if rollback.OK {
			detail += "；已回滚为停用"
		} else {
			detail += "；回滚失败，请立即检查 ufw 状态"
		}
	}
	return coded(CodeApplyFailed, detail)
}

func (m *Manager) runDisableRollback(ctx context.Context) Rollback {
	out := Rollback{Attempted: true}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	res, err := m.run(ctx, "ufw", "disable")
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	if res.ExitCode != 0 {
		out.Detail = commandDetail(res)
		return out
	}
	out.OK = true
	out.Detail = "已执行 ufw disable"
	return out
}

func (m *Manager) ufwActive(ctx context.Context) (bool, error) {
	res, err := m.run(ctx, "ufw", "status")
	if err != nil {
		return false, coded(CodeInspectFailed, "执行 ufw status 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return false, coded(CodeInspectFailed, "ufw status 返回非零状态："+commandDetail(res))
	}
	return strings.Contains(strings.ToLower(res.Stdout), "status: active"), nil
}

func (m *Manager) ufwSnapshot(ctx context.Context) (string, error) {
	res, err := m.run(ctx, "ufw", "status", "numbered")
	if err != nil {
		return "", coded(CodeInspectFailed, "执行 ufw status numbered 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return "", coded(CodeInspectFailed,
			"ufw status numbered 返回非零状态："+commandDetail(res))
	}
	return res.Stdout, nil
}
