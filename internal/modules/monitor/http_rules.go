package monitor

import (
	"context"
	"net/http"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/metrics"
)

func (m *Module) handleRules(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	rules, err := m.store.ListRules(r.Context())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules, "count": len(rules)})
}

func (m *Module) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	var in metrics.RuleInput
	if err := decodeStrict(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
		return
	}
	rule, err := m.store.CreateRule(r.Context(), in, m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditRule(r, "monitor.rule.create", rule, nil)
	writeJSON(w, http.StatusCreated, rule)
}

func (m *Module) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	var in metrics.RuleInput
	if err := decodeStrict(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	rule, err := m.store.UpdateRule(r.Context(), id, in, m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditRule(r, "monitor.rule.update", rule, nil)
	writeJSON(w, http.StatusOK, rule)
}

func (m *Module) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	rule, err := m.store.GetRule(r.Context(), id)
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	if confirm != rule.Name && confirm != rule.ID {
		writeError(w, http.StatusUnprocessableEntity, "monitor_confirm_invalid",
			"confirm 必须等于规则名称")
		return
	}
	if err := m.store.DeleteRule(r.Context(), id); err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditRule(r, "monitor.rule.delete", rule, nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (m *Module) auditRule(r *http.Request, event string, rule metrics.Rule, extra map[string]any) {
	m.auditRuleCtx(r.Context(), event, rule, extra)
}

func (m *Module) auditRuleCtx(ctx context.Context, event string, rule metrics.Rule, extra map[string]any) {
	fields := map[string]any{
		"rule_id": rule.ID, "name": rule.Name, "metric": rule.Metric,
		"operator": rule.Operator, "threshold": rule.Threshold,
		"duration_sec": rule.DurationSec, "enabled": rule.Enabled,
	}
	for k, v := range extra {
		fields[k] = v
	}
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Tool: "monitor.alert",
		Actor: approval.ActorFrom(ctx), Extra: fields,
	})
}
