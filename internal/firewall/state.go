package firewall

import (
	"encoding/json"
	"fmt"

	"saopanel/pkg/protocol"
)

const stateVersion = 1

type persistedChange struct {
	Version int                     `json:"version"`
	Change  protocol.FirewallChange `json:"change"`
}

// ensureLoadedLocked reads every persisted change once. Malformed files are
// skipped with a warning instead of making the whole firewall tool unusable.
func (m *Manager) ensureLoadedLocked() error {
	if m.loaded {
		return nil
	}
	if m.opts.Host == nil {
		return coded(protocol.CodeFirewallUnavailable, "防火墙执行层未初始化")
	}
	files, err := m.opts.Host.LoadPending()
	if err != nil {
		return coded(protocol.CodeFirewallStateFailed, "读取防火墙状态失败："+err.Error())
	}
	for _, file := range files {
		m.loadOneLocked(file)
	}
	m.loaded = true
	return nil
}

func (m *Manager) loadOneLocked(file PendingFile) {
	var state persistedChange
	if err := json.Unmarshal(file.Data, &state); err != nil {
		m.warnLocked("忽略无法解析的防火墙状态文件 " + file.Name)
		return
	}
	change := state.Change
	if !ValidID(change.ID) || !ValidID(change.Rule.ID) {
		m.warnLocked("忽略规则标识无效的防火墙状态文件 " + file.Name)
		return
	}
	rule, err := NormalizeRule(change.Rule, true)
	if err != nil {
		m.warnLocked("忽略规则内容无效的防火墙状态文件 " + file.Name)
		return
	}
	if !knownStatus(change.Status) {
		m.warnLocked("忽略状态未知的防火墙状态文件 " + file.Name)
		return
	}
	ports, err := validateGuardPorts(change.GuardPorts)
	if err != nil {
		m.warnLocked("忽略 guard_ports 无效的防火墙状态文件 " + file.Name)
		return
	}
	change.Rule = rule
	change.GuardPorts = ports
	if _, exists := m.changes[change.ID]; exists {
		m.warnLocked("忽略重复的防火墙变更 " + change.ID)
		return
	}
	m.changes[change.ID] = change
}

func knownStatus(status string) bool {
	switch status {
	case protocol.FirewallStatusPending, protocol.FirewallStatusApplying,
		protocol.FirewallStatusApplied, protocol.FirewallStatusCancelled,
		protocol.FirewallStatusRolledBack, protocol.FirewallStatusFailed,
		protocol.FirewallStatusUndone:
		return true
	default:
		return false
	}
}

func (m *Manager) saveLocked(change protocol.FirewallChange) error {
	if m.opts.Host == nil {
		return coded(protocol.CodeFirewallUnavailable, "防火墙执行层未初始化")
	}
	raw, err := json.Marshal(persistedChange{Version: stateVersion, Change: change})
	if err != nil {
		return coded(protocol.CodeFirewallStateFailed, "编码防火墙状态失败："+err.Error())
	}
	if err := m.opts.Host.WritePending(change.ID, raw); err != nil {
		return coded(protocol.CodeFirewallStateFailed, "保存防火墙状态失败："+err.Error())
	}
	m.changes[change.ID] = change
	return nil
}

func (m *Manager) warnLocked(message string) {
	if len(m.warnings) >= 20 {
		return
	}
	if message == "" {
		return
	}
	m.warnings = append(m.warnings, message)
}

func (m *Manager) warningsLocked() []string {
	return append([]string(nil), m.warnings...)
}

func changeReason(code, message string) string {
	if code == "" {
		return message
	}
	if message == "" {
		return code
	}
	return fmt.Sprintf("%s: %s", code, message)
}
