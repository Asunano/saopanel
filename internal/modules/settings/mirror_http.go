package settings

// Download mirror endpoints. The mode lives in panel.yaml so the installer,
// updater and panel checker share one answer; saving reloads the update
// service in place when it is wired.

import (
	"net/http"

	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/mirror"
)

type mirrorResponse struct {
	Mode        string   `json:"mode"`
	Mirrors     []string `json:"mirrors"`
	DefaultMode string   `json:"default_mode"`
}

type mirrorRequest struct {
	Mode *string `json:"mode"`
}

func mirrorConfigResponse(mode string) mirrorResponse {
	return mirrorResponse{
		Mode:        mode,
		Mirrors:     mirror.OfficialMirrorsList(),
		DefaultMode: mirror.DefaultMode,
	}
}

func (m *Module) handleMirrorGet(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	current, err := config.ReadMirrorSettings(m.deps.ConfigPath)
	if err != nil {
		m.deps.Logger.Error("read mirror settings", "err", err)
		writeError(w, http.StatusInternalServerError, "settings_unavailable", "cannot read mirror settings")
		return
	}
	writeJSON(w, http.StatusOK, mirrorConfigResponse(current.Mode))
}

func (m *Module) handleMirrorPut(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	var req mirrorRequest
	if err := decodeStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if req.Mode == nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", "mode is required")
		return
	}
	mode, err := mirror.NormalizeMode(*req.Mode)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.SaveMirrorSettings(m.deps.ConfigPath, mode); err != nil {
		m.deps.Logger.Error("save mirror settings", "err", err)
		writeError(w, http.StatusInternalServerError, "save_failed", "cannot save mirror settings")
		return
	}
	m.reloadMirrorMode(mode)
	audit.Emit(r.Context(), audit.Event{
		Event:  "settings.mirror.updated",
		Module: Name,
		Actor:  approval.ActorFrom(r.Context()),
		Extra:  map[string]any{"mode": mode},
	})
	writeJSON(w, http.StatusOK, mirrorConfigResponse(mode))
}

func (m *Module) reloadMirrorMode(mode string) {
	if m.deps.Update == nil {
		return
	}
	if err := m.deps.Update.Reload(); err != nil {
		m.deps.Logger.Warn("reload update settings after mirror save", "err", err)
		st := m.deps.Update.Settings()
		st.MirrorMode = mode
		m.deps.Update.ApplySettings(st)
	}
}
