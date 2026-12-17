package settings

// Signed update-channel endpoints. Reading the feed is a network operation;
// changing the policy is a panel.yaml write and never an automatic upgrade.

import (
	"errors"
	"net/http"
	"net/url"

	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/update"
)

type updateResponse struct {
	update.Status
	RestartRequired bool `json:"restart_required"`
}

type updateRequest struct {
	Enabled     *bool   `json:"enabled"`
	AutoInstall *bool   `json:"auto_install"`
	Channel     *string `json:"channel"`
	URL         *string `json:"url"`
	PubKey      *string `json:"pubkey"`
}

type updateApplyRequest struct {
	Version string `json:"version"`
}

func (m *Module) handleUpdateGet(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "update_unavailable", "update checker is not wired")
		return
	}
	writeJSON(w, http.StatusOK, updateResponse{Status: m.deps.Update.Status()})
}

func (m *Module) handleUpdatePut(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "update_unavailable", "update checker is not wired")
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	var req updateRequest
	if err := decodeStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	interval := m.deps.Update.Settings().IntervalHours
	if current, err := config.ReadUpdateSettings(m.deps.ConfigPath); err == nil {
		interval = current.IntervalHours
	}
	in, err := req.settings(interval)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.ValidateUpdateSettings(in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.SaveUpdateSettings(m.deps.ConfigPath, in); err != nil {
		m.deps.Logger.Error("save update settings", "err", err)
		writeError(w, http.StatusInternalServerError, "save_failed", "cannot save update settings")
		return
	}
	if err := m.deps.Update.Reload(); err != nil {
		// The file is saved; the next process boot still sees it. Report the
		// reload failure instead of pretending the running loop picked it up.
		m.deps.Logger.Warn("reload update settings", "err", err)
		m.deps.Update.ApplySettings(serviceSettings(in, m.deps.Update.Settings().MirrorMode))
	}
	audit.Emit(r.Context(), audit.Event{
		Event:  "settings.update.updated",
		Module: Name,
		Actor:  approval.ActorFrom(r.Context()),
		Extra: map[string]any{
			"enabled":      in.Enabled,
			"auto_install": in.AutoInstall,
			"channel":      in.Channel,
			"url_host":     hostOf(in.URL),
			"pubkey_set":   in.PubKey != "",
		},
	})
	writeJSON(w, http.StatusOK, updateResponse{Status: m.deps.Update.Status()})
}

func (m *Module) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "update_unavailable", "update checker is not wired")
		return
	}
	var req updateApplyRequest
	if err := decodeStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	status := m.deps.Update.Status()
	if !status.Available || status.Latest == "" {
		writeError(w, http.StatusConflict, "update_not_available", "no newer release is available")
		return
	}
	if req.Version != "" && req.Version != status.Latest {
		writeError(w, http.StatusUnprocessableEntity, "version_mismatch", "requested version is not the available release")
		return
	}
	taskID, err := m.deps.Update.RequestInstall(status.Latest)
	if err != nil {
		m.deps.Logger.Error("request update install", "err", err)
		writeError(w, http.StatusInternalServerError, "update_request_failed", "cannot queue the update")
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event:  "settings.update.install_requested",
		Module: Name,
		Actor:  approval.ActorFrom(r.Context()),
		Extra:  map[string]any{"version": status.Latest, "task_id": taskID},
	})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"started": true, "version": status.Latest, "task_id": taskID,
	})
}

func (m *Module) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "update_unavailable", "update checker is not wired")
		return
	}
	status, err := m.deps.Update.CheckNow(r.Context())
	if httpStatus, code, msg, ok := updateCheckError(err); ok {
		writeError(w, httpStatus, code, msg)
		return
	}
	// A network/signature failure is a completed check with an error in
	// the status; the UI shows the reason and keeps the last result.
	writeJSON(w, http.StatusOK, updateResponse{Status: status})
}

func updateCheckError(err error) (int, string, string, bool) {
	switch {
	case errors.Is(err, update.ErrDisabled):
		return http.StatusConflict, "update_disabled", "automatic update checks are disabled", true
	case errors.Is(err, update.ErrNoURL):
		return http.StatusConflict, "update_url_empty", "update.url is empty", true
	case errors.Is(err, update.ErrNoPubKey):
		return http.StatusConflict, "update_pubkey_missing", "no release public key is pinned", true
	case errors.Is(err, update.ErrRateLimited):
		return http.StatusTooManyRequests, "update_rate_limited", "check again shortly", true
	case errors.Is(err, update.ErrBusy):
		return http.StatusConflict, "update_in_progress", "a check is already running", true
	}
	return 0, "", "", false
}

func (req updateRequest) settings(interval int) (config.UpdateSettings, error) {
	if req.Enabled == nil || req.AutoInstall == nil || req.Channel == nil || req.URL == nil || req.PubKey == nil {
		return config.UpdateSettings{}, errors.New("all update settings fields are required")
	}
	if interval <= 0 {
		interval = config.DefaultUpdateIntervalHours
	}
	return config.UpdateSettings{
		Enabled:       *req.Enabled,
		AutoInstall:   *req.AutoInstall,
		Channel:       *req.Channel,
		URL:           *req.URL,
		PubKey:        *req.PubKey,
		IntervalHours: interval,
	}, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func serviceSettings(in config.UpdateSettings, mirrorMode string) update.Settings {
	return update.Settings{
		Enabled:       in.Enabled,
		AutoInstall:   in.AutoInstall,
		Channel:       in.Channel,
		URL:           in.URL,
		PubKey:        in.PubKey,
		IntervalHours: in.IntervalHours,
		MirrorMode:    mirrorMode,
	}
}
