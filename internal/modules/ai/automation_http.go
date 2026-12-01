package ai

import (
	"net/http"

	"saopanel/internal/ai/automation"
)

func (m *Module) handleAutomationGet(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.automationReady(w) {
		return
	}
	cfg, err := m.auto.Config.Get(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "automation_read_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": cfg})
}

func (m *Module) handleAutomationSave(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.automationReady(w) {
		return
	}
	var in automation.Config
	if !decodeJSON(w, r, &in) {
		return
	}
	cfg, err := m.auto.Config.Save(r.Context(), in)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "automation_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": cfg})
}

func (m *Module) handleAutomationRun(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.automationReady(w) {
		return
	}
	result, err := m.auto.Run(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "automation_run_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (m *Module) automationReady(w http.ResponseWriter) bool {
	if m.auto == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "automation_unavailable",
			"巡检自动化尚未接线")
		return false
	}
	return true
}
