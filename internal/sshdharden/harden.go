package sshdharden

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const escapeWindow = 24 * time.Hour

var userNameRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

type hardenPlan struct {
	target      target
	result      protocol.SSHHardenResult
	mainNew     []byte
	managedNew  []byte
	mainCurrent []byte
	changed     bool
}

// Harden performs one dry-run or apply. All file changes happen under the
// manager lock; a caller cannot race two applies against the same daemon.
func (m *Manager) Harden(ctx context.Context, req protocol.SSHHardenRequest) (protocol.SSHHardenResult, error) {
	if !m.mu.TryLock() {
		return protocol.SSHHardenResult{}, coded(protocol.CodeSSHBusy, "SSH 加固任务正在进行")
	}
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return protocol.SSHHardenResult{}, coded(protocol.CodeSSHUnavailable, "SSH 执行层未初始化")
	}
	plan, err := m.preparePlan(ctx, req)
	if err != nil {
		return plan.result, err
	}
	if req.DryRun {
		return plan.result, nil
	}
	if !plan.changed {
		return plan.result, resultError(protocol.CodeSSHNoChanges, "SSH 配置已经是目标状态", plan.result)
	}
	return m.apply(ctx, req, plan)
}

func (m *Manager) preparePlan(ctx context.Context, req protocol.SSHHardenRequest) (hardenPlan, error) {
	var plan hardenPlan
	if err := validateRequest(req); err != nil {
		return plan, err
	}
	t, err := m.resolveTarget()
	if err != nil {
		return plan, err
	}
	plan.target = t
	cfg, err := readConfig(m.opts.Root)
	if err != nil {
		return plan, err
	}
	main, err := os.ReadFile(t.main)
	if err != nil {
		return plan, coded(protocol.CodeSSHConfigInvalid, "读取 SSH 主配置失败："+err.Error())
	}
	plan.mainCurrent = main
	managedCurrent, _ := os.ReadFile(t.managed)
	plan.managedNew = renderManaged(planPorts(cfg.ports, req.Port), protocolRequest{
		DisableRoot: req.DisableRoot, DisablePassword: req.DisablePassword,
	}, managedCurrent)
	plan.mainNew, err = renderMain(main, t.managed)
	if err != nil {
		return plan, err
	}
	plan.changed = !bytes.Equal(plan.mainNew, main) || !bytes.Equal(plan.managedNew, managedCurrent)
	plan.result = planResult(m, t, cfg.ports, planPorts(cfg.ports, req.Port), req)
	plan.result.Changed = plan.changed
	if err := m.checkPlan(ctx, &plan, req); err != nil {
		return plan, err
	}
	return plan, nil
}

func validateRequest(req protocol.SSHHardenRequest) error {
	if req.Port < 1 || req.Port > 65535 {
		return coded(protocol.CodeSSHPortInvalid, "SSH 端口必须在 1..65535")
	}
	if req.DisableRoot || req.DisablePassword {
		if req.AdminUser == "" {
			return coded(protocol.CodeSSHUserInvalid, "禁用 root 或密码登录前必须指定一个有公钥的管理用户")
		}
		if !userNameRE.MatchString(req.AdminUser) {
			return coded(protocol.CodeSSHUserInvalid, "SSH 管理用户名不合法")
		}
		if req.DisableRoot && req.AdminUser == "root" {
			return coded(protocol.CodeSSHUserInvalid, "禁用 root 登录时管理用户不能是 root")
		}
	}
	return nil
}

func planPorts(current []int, next int) []int {
	out := []int{next}
	for _, port := range current {
		if port != next && !hasPort(out, port) {
			out = append(out, port)
		}
	}
	return out
}

func planResult(m *Manager, t target, current, targetPorts []int, req protocol.SSHHardenRequest) protocol.SSHHardenResult {
	escape := escapePorts(current, req.Port)
	out := protocol.SSHHardenResult{
		Available: true, DryRun: req.DryRun, Hostname: m.hostname(),
		ConfigPath: t.main, ManagedPath: t.managed, Unit: t.unit,
		CurrentPorts: append([]int(nil), current...),
		TargetPorts:  append([]int(nil), targetPorts...),
		EscapePorts:  escape,
		Steps:        []string{},
	}
	if len(escape) > 0 {
		out.EscapeUntil = m.now().Add(escapeWindow)
		if state, err := readState(m.opts.StateDir); err == nil && state.ManagedPath == t.managed && state.NewPort == req.Port {
			out.EscapeUntil = state.Until
		}
	}
	return out
}

func escapePorts(current []int, next int) []int {
	var out []int
	for _, port := range current {
		if port != next {
			out = append(out, port)
		}
	}
	return out
}

func (m *Manager) checkPlan(ctx context.Context, plan *hardenPlan, req protocol.SSHHardenRequest) error {
	cfg, err := readConfig(m.opts.Root)
	if err != nil {
		return err
	}
	if (req.DisableRoot || req.DisablePassword) && cfg.matchBlocks > 0 {
		return resultError(protocol.CodeSSHConfigInvalid,
			"SSH 配置包含 Match 块，当前最小实现不能保证认证加固全局生效；请先人工合并", plan.result)
	}
	if plan.changed && len(plan.result.EscapePorts) > 0 {
		if cfg.portsInIncludes {
			return resultError(protocol.CodeSSHIncludePortUnsupported,
				"Include 文件中存在 Port 指令；为避免旧端口永久放开，请先人工合并", plan.result)
		}
	}
	if req.DisableRoot || req.DisablePassword {
		key, err := m.publicKey(req.AdminUser)
		plan.result.PublicKey = key
		if err != nil {
			return resultError(codeOf(err), err.Error(), plan.result)
		}
	}
	if _, err := m.runSshdTest(ctx, plan.target); err != nil {
		plan.result.Reason = err.Error()
		return resultError(protocol.CodeSSHConfigInvalid, "当前 SSH 配置未通过 sshd -t："+err.Error(), plan.result)
	}
	plan.result.Steps = planSteps(plan, req)
	return nil
}

func planSteps(plan *hardenPlan, req protocol.SSHHardenRequest) []string {
	steps := []string{
		"已读取 " + plan.target.main,
		"目标端口：" + joinPorts(plan.result.TargetPorts),
	}
	if len(plan.result.EscapePorts) > 0 {
		steps = append(steps, "旧端口逃生窗口："+joinPorts(plan.result.EscapePorts)+" 保留 24 小时")
	}
	if plan.result.PublicKey.Valid {
		steps = append(steps, fmt.Sprintf("管理用户 %s 已有 %d 把可用公钥", req.AdminUser, plan.result.PublicKey.Keys))
	}
	if req.DisableRoot {
		steps = append(steps, "将写入 PermitRootLogin no")
	}
	if req.DisablePassword {
		steps = append(steps, "将写入 PasswordAuthentication no / KbdInteractiveAuthentication no")
	}
	return steps
}

func joinPorts(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ", ")
}

func (m *Manager) runSshdTest(ctx context.Context, t target) (string, error) {
	out, err := m.opts.Host.SshdTest(ctx, t.sshd, t.main)
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return msg, coded(protocol.CodeSSHValidateFailed, "sshd -t 失败："+msg)
	}
	return out, nil
}

func (m *Manager) verifyEffective(ctx context.Context, t target, req protocol.SSHHardenRequest, targetPorts []int) error {
	out, err := m.opts.Host.SshdEffective(ctx, t.sshd, t.main)
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return coded(protocol.CodeSSHValidateFailed, "sshd -T 失败："+msg)
	}
	got := parseEffective(out)
	if !samePorts(got.ports, targetPorts) {
		return coded(protocol.CodeSSHValidateFailed,
			fmt.Sprintf("sshd -T 生效端口为 %s，目标为 %s", joinPorts(got.ports), joinPorts(targetPorts)))
	}
	if req.DisableRoot && got.values["permitrootlogin"] != "no" {
		return coded(protocol.CodeSSHValidateFailed, "sshd -T 未确认 PermitRootLogin no")
	}
	if req.DisablePassword && got.values["passwordauthentication"] != "no" {
		return coded(protocol.CodeSSHValidateFailed, "sshd -T 未确认 PasswordAuthentication no")
	}
	if req.DisablePassword && got.values["kbdinteractiveauthentication"] != "no" {
		return coded(protocol.CodeSSHValidateFailed, "sshd -T 未确认 KbdInteractiveAuthentication no")
	}
	return nil
}

func samePorts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for _, port := range a {
		if !hasPort(b, port) {
			return false
		}
	}
	return true
}

func codeOf(err error) string {
	if code, ok := asCoded(err); ok {
		return code
	}
	return protocol.CodeSSHUnavailable
}

func (m *Manager) reload(ctx context.Context, t target) error {
	err := m.opts.Host.Reload(ctx, t.systemctl, t.unit)
	if err != nil {
		return coded(protocol.CodeSSHReloadFailed, "systemctl reload "+t.unit+" 失败："+err.Error())
	}
	return nil
}

func (m *Manager) apply(ctx context.Context, req protocol.SSHHardenRequest, plan hardenPlan) (protocol.SSHHardenResult, error) {
	snaps, dir, err := m.opts.Host.Snapshot(plan.target.main, plan.target.managed)
	if err != nil {
		return plan.result, coded(protocol.CodeSSHWriteFailed, "备份 SSH 配置失败："+err.Error())
	}
	plan.result.BackupDir = dir
	for _, snap := range snaps {
		if snap.Backup != "" {
			plan.result.BackupFiles = append(plan.result.BackupFiles, snap.Backup)
		}
	}
	if err := m.writePlan(plan); err != nil {
		return m.rollback(ctx, plan, snaps, err, false)
	}
	if _, err := m.runSshdTest(ctx, plan.target); err != nil {
		return m.rollback(ctx, plan, snaps, err, false)
	}
	if err := m.verifyEffective(ctx, plan.target, req, plan.result.TargetPorts); err != nil {
		return m.rollback(ctx, plan, snaps, err, false)
	}
	markStepsPassed(&plan.result)
	if err := m.reload(ctx, plan.target); err != nil {
		return m.rollback(ctx, plan, snaps, err, true)
	}
	plan.result.Reloaded = true
	if err := m.saveEscapeState(plan, req); err != nil {
		return m.rollback(ctx, plan, snaps, err, true)
	}
	plan.result.Changed = true
	return plan.result, nil
}

func (m *Manager) writePlan(plan hardenPlan) error {
	outMode := os.FileMode(0o644)
	if info, err := os.Stat(plan.target.main); err == nil {
		outMode = info.Mode().Perm()
	}
	if err := m.opts.Host.WriteFile(plan.target.managed, plan.managedNew, 0o644); err != nil {
		return coded(protocol.CodeSSHWriteFailed, "写入托管配置失败："+err.Error())
	}
	if err := m.opts.Host.WriteFile(plan.target.main, plan.mainNew, outMode); err != nil {
		return coded(protocol.CodeSSHWriteFailed, "写入 SSH 主配置失败："+err.Error())
	}
	return nil
}

func (m *Manager) rollback(ctx context.Context, plan hardenPlan, snaps []Snapshot, cause error, reloadOld bool) (protocol.SSHHardenResult, error) {
	plan.result.RolledBack = true
	if err := m.opts.Host.Restore(snaps); err != nil {
		plan.result.Reason = "恢复失败：" + err.Error()
		return plan.result, resultError(protocol.CodeSSHRollbackFailed,
			"SSH 变更失败且恢复失败；需要人工检查 "+plan.result.BackupDir, plan.result)
	}
	if _, err := m.runSshdTest(ctx, plan.target); err != nil {
		plan.result.Reason = "恢复后 sshd -t 失败：" + err.Error()
		return plan.result, resultError(protocol.CodeSSHRollbackFailed,
			"SSH 变更失败；已恢复文件但 sshd -t 仍失败："+err.Error(), plan.result)
	}
	if reloadOld {
		if err := m.reload(ctx, plan.target); err != nil {
			plan.result.Reason = "恢复后重新加载失败：" + err.Error()
			return plan.result, resultError(protocol.CodeSSHRollbackFailed,
				"已恢复文件但旧配置 reload 失败："+err.Error(), plan.result)
		}
	}
	plan.result.Reason = cause.Error()
	return plan.result, resultError(codeOf(cause), cause.Error()+"；已恢复原配置", plan.result)
}

func markStepsPassed(r *protocol.SSHHardenResult) {
	r.Steps = append(r.Steps, "sshd -t 校验通过", "sshd -T 生效值校验通过")
}

type escapeState struct {
	ManagedPath string    `json:"managed_path"`
	MainPath    string    `json:"main_path"`
	Unit        string    `json:"unit"`
	NewPort     int       `json:"new_port"`
	EscapePorts []int     `json:"escape_ports"`
	Until       time.Time `json:"until"`
}

func (m *Manager) saveEscapeState(plan hardenPlan, req protocol.SSHHardenRequest) error {
	if len(plan.result.EscapePorts) == 0 {
		_ = m.opts.Host.Remove(statePath(m.opts.StateDir))
		return nil
	}
	state := escapeState{
		ManagedPath: plan.target.managed, MainPath: plan.target.main, Unit: plan.target.unit,
		NewPort: req.Port, EscapePorts: plan.result.EscapePorts,
		Until: m.now().Add(escapeWindow),
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return coded(protocol.CodeSSHWriteFailed, "编码旧端口状态失败："+err.Error())
	}
	if err := m.opts.Host.WriteFile(statePath(m.opts.StateDir), raw, 0o600); err != nil {
		return coded(protocol.CodeSSHWriteFailed, "写入旧端口状态失败："+err.Error())
	}
	plan.result.EscapeUntil = state.Until
	plan.result.Steps = append(plan.result.Steps,
		"旧端口 "+joinPorts(state.EscapePorts)+" 保留至 "+state.Until.Format(time.RFC3339))
	return nil
}

func statePath(dir string) string { return filepath.Join(dir, "port-escape.json") }

func readState(dir string) (escapeState, error) {
	var state escapeState
	raw, err := os.ReadFile(statePath(dir))
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(raw, &state)
	return state, err
}
