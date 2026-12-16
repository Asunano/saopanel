package ai

import (
	"net/http"
	"strings"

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
	writeJSON(w, http.StatusOK, map[string]any{"skills": m.expandSkillTools(list)})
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
	writeJSON(w, http.StatusOK, map[string]any{"skills": m.expandSkillTools(list)})
}

// expandSkillTools replaces a scenario's glob patterns with the concrete tool
// names the registry actually publishes, so the skills page answers "which
// permissions does this scenario need" instead of echoing "site.*". A pattern
// that matches nothing is kept: it documents an intent the model must not see.
func (m *Module) expandSkillTools(list []skills.Skill) []skills.Skill {
	if m.reg == nil {
		return list
	}
	names := m.reg.ToolNames()
	for i := range list {
		list[i].Tools = expandPatterns(list[i].Tools, names)
	}
	return list
}

// expandPatterns resolves one scenario's patterns against the live names.
func expandPatterns(patterns, names []string) []string {
	expanded := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		matched := false
		if strings.HasSuffix(pattern, "*") {
			for _, name := range names {
				if strings.HasPrefix(name, strings.TrimSuffix(pattern, "*")) {
					expanded = append(expanded, name)
					matched = true
				}
			}
		}
		if !matched {
			expanded = append(expanded, pattern)
		}
	}
	return expanded
}

func (m *Module) skillsReady(w http.ResponseWriter) bool {
	if m.skills == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "skills_unavailable",
			"技能配置尚未接线")
		return false
	}
	return true
}
