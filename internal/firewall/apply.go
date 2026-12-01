package firewall

import (
	"context"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

func addRuleArgv(rule protocol.FirewallRule) []string {
	return []string{
		"ufw", rule.Action, "proto", rule.Proto, "from", rule.Source,
		"to", "any", "port", fmt.Sprint(rule.Port), "comment", marker(rule.ID),
	}
}

func deleteRuleArgv(number int) []string {
	return []string{"ufw", "--force", "delete", fmt.Sprint(number)}
}

func (m *Manager) applyLocked(ctx context.Context, changeID string) error {
	change, ok := m.changes[changeID]
	if !ok {
		return coded(protocol.CodeFirewallChangeNotFound, "防火墙变更不存在")
	}
	if change.Status != protocol.FirewallStatusPending &&
		change.Status != protocol.FirewallStatusApplying {
		return nil
	}
	change.Status = protocol.FirewallStatusApplying
	change.AppliedAt = nil
	if err := m.saveLocked(change); err != nil {
		return err
	}
	applyCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := m.backendLocked(applyCtx); err != nil {
		return m.applyFailedLocked(change, errorCode(err), err.Error(), ctx)
	}
	attempted, err := m.ensureRuleLocked(applyCtx, &change)
	if err != nil {
		if applyCtx.Err() != nil {
			return m.leaveApplyingLocked(change, applyCtx.Err())
		}
		if attempted {
			m.cleanupAfterFailureLocked(applyCtx, &change)
		}
		return m.applyFailedLocked(change, errorCode(err), err.Error(), ctx)
	}
	change.GuardResults = m.guardLocked(applyCtx, change.GuardPorts)
	if applyCtx.Err() != nil {
		return m.leaveApplyingLocked(change, applyCtx.Err())
	}
	if failed := firstFailedGuard(change.GuardResults); failed != nil {
		return m.guardRollbackLocked(applyCtx, change, failed)
	}
	now := m.now()
	change.Status = protocol.FirewallStatusApplied
	change.AppliedAt = &now
	change.FinishedAt = &now
	change.ReasonCode, change.Reason = "", "规则已写入且自检通过"
	change.Steps = append(change.Steps, "本机 TCP 自检通过",
		"规则已生效："+now.Format(time.RFC3339))
	if err := m.saveLocked(change); err != nil {
		m.changes[change.ID] = change
		return err
	}
	return nil
}

func (m *Manager) ensureRuleLocked(ctx context.Context, change *protocol.FirewallChange) (bool, error) {
	rows, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		return false, err
	}
	change.Warnings = append(change.Warnings, warnings...)
	if row, ok := rowByID(rows, change.Rule.ID); ok {
		if !sameManagedRule(change.Rule, row) {
			return false, coded(protocol.CodeFirewallRuleExists,
				"相同规则标识已存在，但内容与本次请求不一致")
		}
		change.Steps = append(change.Steps, "ufw 中已存在同一受管规则，跳过重复添加")
		return false, nil
	}
	res, err := m.runLocked(ctx, addRuleArgv(change.Rule)...)
	if err != nil {
		return true, coded(protocol.CodeFirewallApplyFailed, "执行 ufw 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return true, coded(protocol.CodeFirewallApplyFailed,
			"ufw 添加规则失败："+commandDetail(res))
	}
	change.Steps = append(change.Steps, "已执行固定 argv 的 ufw 添加规则")
	verified, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		return true, err
	}
	change.Warnings = append(change.Warnings, warnings...)
	row, ok := rowByID(verified, change.Rule.ID)
	if !ok {
		return true, coded(protocol.CodeFirewallApplyFailed,
			"ufw 命令结束后未找到本次规则标记")
	}
	if !sameManagedRule(change.Rule, row) {
		return true, coded(protocol.CodeFirewallApplyFailed,
			"ufw 返回的规则内容与本次请求不一致")
	}
	return true, nil
}

func rowByID(rows []protocol.FirewallManagedRule, id string) (protocol.FirewallManagedRule, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return protocol.FirewallManagedRule{}, false
}

func (m *Manager) cleanupAfterFailureLocked(ctx context.Context, change *protocol.FirewallChange) {
	if err := m.deleteMarkedLocked(ctx, change.Rule); err != nil {
		change.Warnings = append(change.Warnings,
			"添加失败后的清理未完成："+err.Error())
		return
	}
	change.Warnings = append(change.Warnings, "添加失败后已清理本次规则标记")
}

func (m *Manager) applyFailedLocked(change protocol.FirewallChange, code, message string,
	parent context.Context) error {
	if parent.Err() != nil {
		return m.leaveApplyingLocked(change, parent.Err())
	}
	now := m.now()
	change.Status = protocol.FirewallStatusFailed
	change.FinishedAt = &now
	change.ReasonCode, change.Reason = code, message
	change.Steps = append(change.Steps, "执行失败："+message)
	if err := m.saveLocked(change); err != nil {
		m.changes[change.ID] = change
		return err
	}
	return coded(code, message)
}

func (m *Manager) leaveApplyingLocked(change protocol.FirewallChange, cause error) error {
	change.Status = protocol.FirewallStatusApplying
	change.ReasonCode = protocol.CodeFirewallApplyFailed
	change.Reason = "执行被中断，agent 重启后会继续：" + cause.Error()
	if err := m.saveLocked(change); err != nil {
		m.changes[change.ID] = change
	}
	return coded(protocol.CodeFirewallApplyFailed, change.Reason)
}

func (m *Manager) guardRollbackLocked(ctx context.Context, change protocol.FirewallChange,
	failed *protocol.FirewallGuardCheck) error {
	reason := fmt.Sprintf("本机 TCP 自检失败：端口 %d", failed.Port)
	if failed.Error != "" {
		reason += "（" + strings.TrimSpace(failed.Error) + "）"
	}
	deleteErr := m.deleteMarkedLocked(ctx, change.Rule)
	now := m.now()
	change.FinishedAt = &now
	change.Steps = append(change.Steps, "自检失败，正在删除本次规则标记")
	if deleteErr != nil {
		change.Status = protocol.FirewallStatusFailed
		change.RolledBack = false
		change.ReasonCode = protocol.CodeFirewallRollbackFailed
		change.Reason = reason + "；自动删除失败：" + deleteErr.Error()
		change.Warnings = append(change.Warnings, "自动回滚未完成："+deleteErr.Error())
		change.Steps = append(change.Steps, "规则可能仍在 ufw 中，需要人工检查")
		if err := m.saveLocked(change); err != nil {
			m.changes[change.ID] = change
			return err
		}
		return coded(protocol.CodeFirewallRollbackFailed, change.Reason)
	}
	change.Status = protocol.FirewallStatusRolledBack
	change.RolledBack = true
	change.ReasonCode, change.Reason = protocol.CodeFirewallGuardFailed, reason
	change.Steps = append(change.Steps, "已删除本次规则标记")
	if err := m.saveLocked(change); err != nil {
		m.changes[change.ID] = change
		return err
	}
	return coded(protocol.CodeFirewallGuardFailed, change.Reason)
}
