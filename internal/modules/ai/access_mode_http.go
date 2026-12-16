package ai

// HTTP helpers for the conversation access-mode field.

import (
	"net/http"
	"strings"

	"saopanel/internal/core/audit"
)

// saveAccessMode validates the PUT's optional access_mode and returns its
// normalized value. Empty means "keep the stored column".
func saveAccessMode(w http.ResponseWriter, raw string) (string, bool) {
	if v := strings.TrimSpace(raw); v != "" && !validAccessMode(v) {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid",
			"access_mode must be read, workspace or full")
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(raw)), true
}

// noteModeChange audits an access-mode switch and drops any in-memory grant
// that was authorized for the old reach.
func (m *Module) noteModeChange(r *http.Request, id, oldMode, newMode string) {
	if newMode == "" || newMode == oldMode {
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "ai.access_mode", Module: Name, SessionID: id,
		Extra: map[string]any{"from": oldMode, "to": newMode},
	})
	if clearer, ok := m.deps.Loop.(interface{ ClearGrant(string) }); ok {
		clearer.ClearGrant(id)
	}
}
