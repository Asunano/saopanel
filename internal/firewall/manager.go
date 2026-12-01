package firewall

import (
	"context"
	"time"

	"saopanel/pkg/protocol"
)

// Inspect reports the host and every rule carrying a valid saopanel marker.
// Environment verdicts are data here (Available=false plus a reason code), so
// the UI can render "ufw missing/inactive/unsupported" without pretending a
// write is possible.
func (m *Manager) Inspect(ctx context.Context) (protocol.FirewallResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return protocol.FirewallResult{}, err
	}
	out := m.newResultLocked()
	backend, err := m.backendLocked(ctx)
	out.Backend = backend.Name
	if err != nil {
		out.ReasonCode = errorCode(err)
		out.Reason = err.Error()
		return out, nil
	}
	out.Active, out.Available = true, true
	rules, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		out.Available = false
		out.ReasonCode = errorCode(err)
		out.Reason = err.Error()
		return out, nil
	}
	out.Rules = rules
	out.Warnings = append(out.Warnings, warnings...)
	return out, nil
}

// Plan validates and reads the host, but never writes state or a rule.
func (m *Manager) Plan(ctx context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return protocol.FirewallResult{}, err
	}
	rule, ports, err := requestRule(req, true)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	backend, err := m.backendLocked(ctx)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	rules, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	if err := checkRuleCollision(rule, rules); err != nil {
		return protocol.FirewallResult{}, err
	}
	out := m.newResultLocked()
	out.Available, out.Active, out.Backend = true, true, backend.Name
	out.Warnings = append(out.Warnings, warnings...)
	out.Plan = buildPlan(m.opts.Hostname, backend.Name, rule, ports, rules, warnings)
	return out, nil
}

// Schedule records a pending change. The ufw write happens only from Tick
// after the 60-second deadline, or from Resume when that deadline already
// passed while the agent was down.
func (m *Manager) Schedule(ctx context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return protocol.FirewallResult{}, err
	}
	rule, ports, err := requestRule(req, true)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	if m.busyLocked() {
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallBusy,
			"已有待生效或正在执行的防火墙变更")
	}
	backend, err := m.backendLocked(ctx)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	rules, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	if err := checkRuleCollision(rule, rules); err != nil {
		return protocol.FirewallResult{}, err
	}
	changeID, err := NewID()
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	now := m.now()
	change := protocol.FirewallChange{
		ID: changeID, Rule: rule, Status: protocol.FirewallStatusPending,
		CreatedAt: now, EffectiveAt: now.Add(m.opts.UndoWindow),
		UndoDeadline: now.Add(m.opts.UndoWindow),
		GuardPorts:   append([]int(nil), ports...),
		Steps: []string{
			"已调度 " + describeRule(rule),
			"生效时间 " + now.Add(m.opts.UndoWindow).Format(time.RFC3339),
		},
		Warnings: append([]string(nil), warnings...),
	}
	if err := m.saveLocked(change); err != nil {
		return protocol.FirewallResult{}, err
	}
	out := m.newResultLocked()
	out.Available, out.Active, out.Backend = true, true, backend.Name
	out.Rules = rules
	out.Change = cloneChange(&change)
	out.Warnings = append(out.Warnings, warnings...)
	return out, nil
}

// Get returns one change without running a command.
func (m *Manager) Get(ctx context.Context, changeID string) (protocol.FirewallResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return protocol.FirewallResult{}, err
	}
	change, err := m.changeLocked(changeID)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	out := m.newResultLocked()
	out.Available = true
	out.Change = cloneChange(&change)
	return out, nil
}

// Undo is both the pending-window cancel and the post-apply rule deletion. A
// pending cancel returns before any host call, so it runs no ufw command.
func (m *Manager) Undo(ctx context.Context, changeID string) (protocol.FirewallResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return protocol.FirewallResult{}, err
	}
	change, err := m.changeLocked(changeID)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	switch change.Status {
	case protocol.FirewallStatusPending:
		return m.cancelLocked(change)
	case protocol.FirewallStatusApplied:
		return m.undoAppliedLocked(ctx, change)
	case protocol.FirewallStatusFailed:
		return m.undoAppliedLocked(ctx, change)
	case protocol.FirewallStatusCancelled, protocol.FirewallStatusUndone:
		return m.changeResultLocked(change), nil
	case protocol.FirewallStatusApplying:
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallBusy,
			"规则正在执行，不能再取消")
	default:
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallNotUndoable,
			"该防火墙变更已结束，不能撤销")
	}
}
