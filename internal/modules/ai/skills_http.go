package ai

import (
	"net/http"

	"saopanel/internal/ai/skills"
)

func (m *Module) handleSkillsList(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.skillsReady(w) {
		return
	}
	list, err := m.skills.List(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "skills_read_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": list})
}

func (m *Module) handleSkillsSave(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.skillsReady(w) {
		return
	}
	var in struct {
		Skills []skills.Update `json:"skills"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	list, err := m.skills.Set(r.Context(), in.Skills)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "skills_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": list})
}

func (m *Module) skillsReady(w http.ResponseWriter) bool {
	if m.skills == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "skills_unavailable",
			"技能配置尚未接线")
		return false
	}
	return true
}
