package firewall

import (
	"context"
	"strings"

	"saopanel/pkg/protocol"
)

func (m *Manager) busyLocked() bool {
	for _, change := range m.changes {
		if change.Status == protocol.FirewallStatusPending ||
			change.Status == protocol.FirewallStatusApplying {
			return true
		}
	}
	return false
}

func (m *Manager) changeLocked(changeID string) (protocol.FirewallChange, error) {
	if !ValidID(strings.TrimSpace(changeID)) {
		return protocol.FirewallChange{}, coded(protocol.CodeFirewallRuleInvalid,
			"change_id 格式无效")
	}
	change, ok := m.changes[strings.TrimSpace(changeID)]
	if !ok {
		return protocol.FirewallChange{}, coded(protocol.CodeFirewallChangeNotFound,
			"防火墙变更不存在")
	}
	return change, nil
}

func (m *Manager) cancelLocked(change protocol.FirewallChange) (protocol.FirewallResult, error) {
	if !m.now().Before(change.EffectiveAt) {
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallCancelClosed,
			"60 秒撤销窗口已结束；规则即将或已经生效")
	}
	now := m.now()
	change.Status = protocol.FirewallStatusCancelled
	change.FinishedAt = &now
	change.ReasonCode, change.Reason = "", "操作员在生效前取消"
	if err := m.saveLocked(change); err != nil {
		return protocol.FirewallResult{}, err
	}
	return m.changeResultLocked(change), nil
}

func (m *Manager) undoAppliedLocked(ctx context.Context,
	change protocol.FirewallChange) (protocol.FirewallResult, error) {
	if _, err := m.backendLocked(ctx); err != nil {
		return protocol.FirewallResult{}, err
	}
	if err := m.deleteMarkedLocked(ctx, change.Rule); err != nil {
		return protocol.FirewallResult{}, err
	}
	now := m.now()
	change.Status = protocol.FirewallStatusUndone
	change.FinishedAt = &now
	change.ReasonCode, change.Reason = "", "操作员删除受管规则"
	if err := m.saveLocked(change); err != nil {
		return protocol.FirewallResult{}, err
	}
	return m.changeResultLocked(change), nil
}

func (m *Manager) changeResultLocked(change protocol.FirewallChange) protocol.FirewallResult {
	out := m.newResultLocked()
	out.Available = true
	out.Change = cloneChange(&change)
	return out
}

func cloneChange(src *protocol.FirewallChange) *protocol.FirewallChange {
	if src == nil {
		return nil
	}
	out := *src
	out.GuardPorts = append([]int(nil), src.GuardPorts...)
	out.GuardResults = append([]protocol.FirewallGuardCheck(nil), src.GuardResults...)
	out.Steps = append([]string(nil), src.Steps...)
	out.Warnings = append([]string(nil), src.Warnings...)
	return &out
}
