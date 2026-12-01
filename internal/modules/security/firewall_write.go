package security

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/firewall"
	"saopanel/pkg/protocol"
)

// FirewallRuleInput is the browser request. Confirm is typed back from the
// agent-reported hostname and is never forwarded to the agent.
type FirewallRuleInput struct {
	Confirm   string `json:"confirm"`
	PlanToken string `json:"plan_token"`
	Action    string `json:"action"`
	Proto     string `json:"proto"`
	Port      int    `json:"port"`
	Source    string `json:"source"`
}

const firewallPlanTTL = 5 * time.Minute

type firewallPlanCache struct {
	Rule       protocol.FirewallRule
	GuardPorts []int
	ExpiresAt  time.Time
}

func (in FirewallRuleInput) rule(id string) protocol.FirewallRule {
	return protocol.FirewallRule{
		ID: id, Action: in.Action, Proto: in.Proto,
		Port: in.Port, Source: in.Source,
	}
}

// FirewallRules inspects ufw and returns only rules carrying saopanel markers.
func (m *Module) FirewallRules(ctx context.Context) (protocol.FirewallResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return m.callFirewall(ctx, protocol.FirewallRequest{Op: protocol.FirewallOpInspect})
}

// FirewallPlan performs the dry run. It creates the rule id the panel will use
// if the operator later confirms, but writes no state and no ufw command.
func (m *Module) FirewallPlan(ctx context.Context, in FirewallRuleInput, actor string) (protocol.FirewallResult, error) {
	ruleID, err := firewall.NewID()
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	rule, err := firewall.NormalizeRule(in.rule(ruleID), true)
	if err != nil {
		emitFirewallEvent(ctx, "security.firewall.preview", "failed", actor, in, protocol.FirewallResult{}, err)
		emitFirewallEvent(ctx, "security.firewall.failed", "failed", actor, in, protocol.FirewallResult{}, err)
		return protocol.FirewallResult{}, err
	}
	ports := firewallGuardPorts(m.config())
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := m.callFirewall(ctx, protocol.FirewallRequest{
		Op: protocol.FirewallOpPlan, Rule: &rule, GuardPorts: ports,
	})
	if err == nil {
		res, err = m.bindFirewallPlan(rule, ports, res)
	}
	emitFirewallEvent(ctx, "security.firewall.preview", firewallOutcome(err, "planned"), actor, in, res, err)
	if err != nil {
		emitFirewallEvent(ctx, "security.firewall.failed", "failed", actor, in, res, err)
	}
	return res, err
}

// ScheduleFirewall repeats the plan against the agent, verifies the operator's
// typed hostname, and only then records the delayed change. The agent repeats
// every environment check when the timer fires.
func (m *Module) ScheduleFirewall(ctx context.Context, in FirewallRuleInput, actor string) (protocol.FirewallResult, error) {
	cached, err := m.lookupFirewallPlan(in.PlanToken)
	if err != nil {
		return failFirewallSchedule(ctx, actor, in, err)
	}
	rule, err := firewall.NormalizeRule(in.rule(cached.Rule.ID), true)
	if err != nil {
		return failFirewallSchedule(ctx, actor, in, err)
	}
	if !sameFirewallRule(rule, cached.Rule) {
		return failFirewallSchedule(ctx, actor, in, coded(protocol.CodeFirewallRuleInvalid,
			"调度规则与预演计划不一致，请重新预演"))
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	plan, err := m.callFirewall(ctx, protocol.FirewallRequest{
		Op: protocol.FirewallOpPlan, Rule: &cached.Rule, GuardPorts: cached.GuardPorts,
	})
	if err != nil {
		return failFirewallSchedule(ctx, actor, in, err)
	}
	if err := checkFirewallConfirm(in.Confirm, plan); err != nil {
		return failFirewallSchedule(ctx, actor, in, err)
	}
	res, err := m.callFirewall(ctx, protocol.FirewallRequest{
		Op: protocol.FirewallOpSchedule, Rule: &cached.Rule, GuardPorts: cached.GuardPorts,
	})
	if err == nil {
		m.consumeFirewallPlan(in.PlanToken)
	}
	emitFirewallEvent(ctx, "security.firewall.schedule", firewallOutcome(err, "scheduled"), actor, in, res, err)
	if err != nil {
		emitFirewallEvent(ctx, "security.firewall.failed", "failed", actor, in, res, err)
	}
	return res, err
}

func failFirewallSchedule(ctx context.Context, actor string, in FirewallRuleInput,
	err error) (protocol.FirewallResult, error) {
	emitFirewallEvent(ctx, "security.firewall.schedule", "failed", actor, in, protocol.FirewallResult{}, err)
	emitFirewallEvent(ctx, "security.firewall.failed", "failed", actor, in, protocol.FirewallResult{}, err)
	return protocol.FirewallResult{}, err
}

func checkFirewallConfirm(confirm string, plan protocol.FirewallResult) error {
	if strings.TrimSpace(confirm) == "" {
		return coded(protocol.CodeFirewallConfirmInvalid, "调度防火墙规则需要输入主机名确认")
	}
	if plan.Hostname == "" || !strings.EqualFold(strings.TrimSpace(confirm), plan.Hostname) {
		return coded(protocol.CodeFirewallConfirmInvalid, "确认主机名与 agent 报告的主机名不一致")
	}
	if plan.Plan == nil || plan.Plan.Hostname != plan.Hostname {
		return coded(protocol.CodeFirewallConfirmInvalid, "agent 预演结果缺少可确认的主机名")
	}
	return nil
}

// bindFirewallPlan issues the panel-side token that schedule must present.
// The agent never sees the token and the browser cannot choose the rule id.
func (m *Module) bindFirewallPlan(rule protocol.FirewallRule, ports []int,
	res protocol.FirewallResult) (protocol.FirewallResult, error) {
	if res.Plan == nil || res.Plan.Rule.ID != rule.ID || !firewall.ValidID(rule.ID) {
		return protocol.FirewallResult{}, coded(CodeAgentUnavailable,
			"agent 预演结果缺少一致的规则标识")
	}
	token, err := newFirewallPlanToken()
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	now := m.config().Now()
	m.mu.Lock()
	if m.firewallPlans == nil {
		m.firewallPlans = map[string]firewallPlanCache{}
	}
	for key, cached := range m.firewallPlans {
		if !now.Before(cached.ExpiresAt) {
			delete(m.firewallPlans, key)
		}
	}
	if len(m.firewallPlans) >= 64 {
		m.firewallPlans = map[string]firewallPlanCache{}
	}
	m.firewallPlans[token] = firewallPlanCache{
		Rule: rule, GuardPorts: append([]int(nil), ports...),
		ExpiresAt: now.Add(firewallPlanTTL),
	}
	m.mu.Unlock()
	res.Plan.Rule = rule
	res.Plan.GuardPorts = append([]int(nil), ports...)
	res.Plan.PlanToken = token
	return res, nil
}

func (m *Module) lookupFirewallPlan(token string) (firewallPlanCache, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return firewallPlanCache{}, coded(protocol.CodeFirewallPlanExpired,
			"调度前需要先预演；预演令牌缺失或已过期")
	}
	now := m.config().Now()
	m.mu.Lock()
	cached, ok := m.firewallPlans[token]
	if ok && !now.Before(cached.ExpiresAt) {
		delete(m.firewallPlans, token)
		ok = false
	}
	m.mu.Unlock()
	if !ok {
		return firewallPlanCache{}, coded(protocol.CodeFirewallPlanExpired,
			"预演令牌缺失或已过期，请重新预演")
	}
	return cached, nil
}

func (m *Module) consumeFirewallPlan(token string) {
	m.mu.Lock()
	delete(m.firewallPlans, strings.TrimSpace(token))
	m.mu.Unlock()
}

func newFirewallPlanToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", coded(protocol.CodeFirewallStateFailed, "生成预演令牌失败")
	}
	return hex.EncodeToString(raw[:]), nil
}

func sameFirewallRule(a, b protocol.FirewallRule) bool {
	return a.ID == b.ID && a.Action == b.Action && a.Proto == b.Proto &&
		a.Port == b.Port && a.Source == b.Source
}

func (m *Module) FirewallChange(ctx context.Context, changeID, actor string) (protocol.FirewallResult, error) {
	changeID = strings.TrimSpace(changeID)
	if !firewall.ValidID(changeID) {
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallRuleInvalid,
			"change_id 格式无效")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := m.callFirewall(ctx, protocol.FirewallRequest{
		Op: protocol.FirewallOpGet, ChangeID: changeID,
	})
	if err == nil {
		m.observeFirewallChange(ctx, actor, res.Change, res.Hostname)
	}
	return res, err
}

// UndoFirewall cancels a pending change without running ufw, or deletes an
// already applied rule by its exact marker.
func (m *Module) UndoFirewall(ctx context.Context, changeID, actor string) (protocol.FirewallResult, error) {
	changeID = strings.TrimSpace(changeID)
	if !firewall.ValidID(changeID) {
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallRuleInvalid,
			"change_id 格式无效")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := m.callFirewall(ctx, protocol.FirewallRequest{
		Op: protocol.FirewallOpUndo, ChangeID: changeID,
	})
	if err != nil {
		emitFirewallEvent(ctx, "security.firewall.failed", "failed", actor,
			FirewallRuleInput{}, protocol.FirewallResult{}, err)
		return res, err
	}
	if res.Change != nil {
		switch res.Change.Status {
		case protocol.FirewallStatusCancelled:
			emitFirewallEvent(ctx, "security.firewall.cancel", "cancelled", actor,
				FirewallRuleInput{}, res, nil)
		case protocol.FirewallStatusUndone:
			emitFirewallEvent(ctx, "security.firewall.undo", "undone", actor,
				FirewallRuleInput{}, res, nil)
		}
		m.observeFirewallChange(ctx, actor, res.Change, res.Hostname)
	}
	return res, nil
}

func firewallOutcome(err error, success string) string {
	if err != nil {
		return "failed"
	}
	return success
}

func emitFirewallEvent(ctx context.Context, event, outcome, actor string,
	in FirewallRuleInput, res protocol.FirewallResult, err error) {
	extra := map[string]any{
		"outcome": outcome,
		"action":  strings.ToLower(strings.TrimSpace(in.Action)),
		"proto":   strings.ToLower(strings.TrimSpace(in.Proto)),
		"port":    in.Port,
		"source":  strings.TrimSpace(in.Source),
	}
	if res.Hostname != "" {
		extra["hostname"] = res.Hostname
	}
	if res.Change != nil {
		extra["change_id"] = res.Change.ID
		extra["rule_id"] = res.Change.Rule.ID
		extra["status"] = res.Change.Status
		extra["guard_ports"] = res.Change.GuardPorts
		extra["effective_at"] = res.Change.EffectiveAt.Format(time.RFC3339)
		extra["undo_deadline"] = res.Change.UndoDeadline.Format(time.RFC3339)
	} else if res.Plan != nil {
		extra["rule_id"] = res.Plan.Rule.ID
		extra["guard_ports"] = res.Plan.GuardPorts
	}
	if err != nil {
		if code := errorCode(err); code != "" {
			extra["error_code"] = code
		}
	}
	audit.Emit(ctx, audit.Event{
		Actor: actor, Event: event, Module: Name, Tool: firewallTool, Extra: extra,
	})
}

// observeFirewallChange audits terminal transitions the panel learns by
// polling. The delayed apply runs on the agent, so this is where apply,
// auto_rollback and asynchronous failures enter the panel audit trail.
func (m *Module) observeFirewallChange(ctx context.Context, actor string,
	change *protocol.FirewallChange, hostname string) {
	if change == nil {
		return
	}
	event := ""
	switch change.Status {
	case protocol.FirewallStatusApplied:
		event = "security.firewall.apply"
	case protocol.FirewallStatusRolledBack:
		event = "security.firewall.auto_rollback"
	case protocol.FirewallStatusFailed:
		event = "security.firewall.failed"
	default:
		return
	}
	m.mu.Lock()
	if m.firewallAuditSeen == nil {
		m.firewallAuditSeen = map[string]string{}
	}
	if m.firewallAuditSeen[change.ID] == change.Status {
		m.mu.Unlock()
		return
	}
	m.firewallAuditSeen[change.ID] = change.Status
	m.mu.Unlock()
	extra := map[string]any{
		"outcome":   change.Status,
		"hostname":  hostname,
		"change_id": change.ID,
		"rule_id":   change.Rule.ID,
		"action":    change.Rule.Action,
		"proto":     change.Rule.Proto,
		"port":      change.Rule.Port,
		"source":    change.Rule.Source,
	}
	if change.ReasonCode != "" {
		extra["error_code"] = change.ReasonCode
	}
	audit.Emit(ctx, audit.Event{
		Actor: actor, Event: event, Module: Name, Tool: firewallTool, Extra: extra,
	})
}

// firewallGuardPorts is the panel's contribution to safety: its own listen
// port, every SSH port, and 80/443 only when they are already listening locally.
func firewallGuardPorts(d Deps) []int {
	out := []int{}
	add := func(port int) {
		if port < 1 || port > 65535 || containsPort(out, port) || len(out) >= firewall.MaxGuardPorts {
			return
		}
		out = append(out, port)
	}
	add(panelStatus(d.PanelListen).Port)
	if ssh := auditSSH(d); ssh.Available {
		for _, port := range ssh.Settings.Ports {
			add(port)
		}
	}
	listeners := collectPorts(d)
	for _, port := range []int{80, 443} {
		if listenerOn(listeners, port) {
			add(port)
		}
	}
	return out
}

func listenerOn(ports PortsResult, port int) bool {
	for _, listener := range ports.Listeners {
		if listener.Port == port {
			return true
		}
	}
	return false
}
