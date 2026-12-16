package settings

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"

	"saopanel/internal/auth"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
)

const codeAdminRequired = "admin_required"

type panelSettingsResponse struct {
	config.PanelSettingsView
	ConfigPath      string `json:"config_path"`
	CurrentClientIP string `json:"current_client_ip"`
	RestartRequired bool   `json:"restart_required"`
}

type panelTLSRequest struct {
	Enabled    *bool   `json:"enabled"`
	Listen     *string `json:"listen"`
	SelfSigned *bool   `json:"self_signed"`
	CertFile   *string `json:"cert_file"`
	KeyFile    *string `json:"key_file"`
}

type dockerRequest struct {
	Enabled            *bool     `json:"enabled"`
	AllowedContainers  *[]string `json:"allowed_containers"`
	AllowAllContainers *bool     `json:"allow_all_containers"`
}

type panelSettingsRequest struct {
	LogLevel           *string          `json:"log_level"`
	MemoryProfile      *string          `json:"memory_profile"`
	HTTPPort           *int             `json:"http_port"`
	AllowedIPs         *[]string        `json:"allowed_ips"`
	TrustedProxies     *[]string        `json:"trusted_proxies"`
	RequireTFAOnPublic *bool            `json:"require_2fa_on_public"`
	PanelTLS           *panelTLSRequest `json:"panel_tls"`
	Docker             *dockerRequest   `json:"docker"`
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	resp, err := m.read(r, false)
	if err != nil {
		m.deps.Logger.Error("read panel settings", "err", err)
		writeError(w, http.StatusInternalServerError, "settings_unavailable", "cannot read panel settings")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// fillMemoryProfile keeps an old client that omits memory_profile from
// resetting an existing tiny setting when it saves the other panel fields.
func (m *Module) fillMemoryProfile(req *panelSettingsRequest) error {
	if req.MemoryProfile != nil {
		return nil
	}
	current, err := config.ReadPanelSettings(m.deps.ConfigPath)
	if err != nil {
		return err
	}
	v := current.MemoryProfile
	req.MemoryProfile = &v
	return nil
}

func (m *Module) handlePut(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	var req panelSettingsRequest
	if err := decodeStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if err := m.fillMemoryProfile(&req); err != nil {
		m.deps.Logger.Error("read panel settings before save", "err", err)
		writeError(w, http.StatusInternalServerError, "settings_unavailable", "cannot read panel settings")
		return
	}
	update, err := req.update()
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.ValidatePanelSettings(update); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.SavePanelSettings(m.deps.ConfigPath, update); err != nil {
		m.deps.Logger.Error("save panel settings", "err", err)
		writeError(w, http.StatusInternalServerError, "save_failed", "cannot save panel settings")
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event:  "settings.panel.updated",
		Module: Name,
		Actor:  approval.ActorFrom(r.Context()),
		Extra: map[string]any{
			"log_level":             update.LogLevel,
			"memory_profile":        update.MemoryProfile,
			"http_port":             update.HTTPPort,
			"allowed_ip_count":      len(update.AllowedIPs),
			"trusted_proxy_count":   len(update.TrustedProxies),
			"require_2fa_on_public": update.RequireTFAOnPublic,
			"panel_tls_enabled":     update.PanelTLS.Enabled,
			"docker_enabled":        update.Docker.Enabled,
			"docker_allow_all":      update.Docker.AllowAllContainers,
		},
	})
	resp, err := m.read(r, true)
	if err != nil {
		m.deps.Logger.Error("read panel settings after save", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"restart_required": true})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (m *Module) read(r *http.Request, restart bool) (panelSettingsResponse, error) {
	if m.deps.ConfigPath == "" {
		return panelSettingsResponse{}, errors.New("config path is not wired")
	}
	view, err := config.ReadPanelSettings(m.deps.ConfigPath)
	if err != nil {
		return panelSettingsResponse{}, err
	}
	return panelSettingsResponse{
		PanelSettingsView: view,
		ConfigPath:        m.deps.ConfigPath,
		CurrentClientIP:   m.clientIP(r),
		RestartRequired:   restart,
	}, nil
}

func (m *Module) clientIP(r *http.Request) string {
	if m.deps.Network == nil {
		addr := remoteAddr(r.RemoteAddr)
		if !addr.IsValid() {
			return ""
		}
		return addr.String()
	}
	return m.deps.Network.ClientIP(r.RemoteAddr, r.Header.Values("X-Forwarded-For"))
}

func (req panelSettingsRequest) update() (config.PanelSettingsUpdate, error) {
	if req.LogLevel == nil || req.MemoryProfile == nil || req.HTTPPort == nil ||
		req.AllowedIPs == nil || req.TrustedProxies == nil || req.RequireTFAOnPublic == nil ||
		req.PanelTLS == nil || req.Docker == nil {
		return config.PanelSettingsUpdate{}, errors.New("all panel settings fields are required")
	}
	tls := req.PanelTLS
	if tls.Enabled == nil || tls.Listen == nil || tls.SelfSigned == nil ||
		tls.CertFile == nil || tls.KeyFile == nil {
		return config.PanelSettingsUpdate{}, errors.New("all panel_tls fields are required")
	}
	docker := req.Docker
	if docker.Enabled == nil || docker.AllowedContainers == nil || docker.AllowAllContainers == nil {
		return config.PanelSettingsUpdate{}, errors.New("all docker fields are required")
	}
	return config.PanelSettingsUpdate{
		LogLevel:           *req.LogLevel,
		MemoryProfile:      *req.MemoryProfile,
		HTTPPort:           *req.HTTPPort,
		AllowedIPs:         append([]string{}, (*req.AllowedIPs)...),
		TrustedProxies:     append([]string{}, (*req.TrustedProxies)...),
		RequireTFAOnPublic: *req.RequireTFAOnPublic,
		PanelTLS: config.PanelTLSSettings{
			Enabled:    *tls.Enabled,
			Listen:     *tls.Listen,
			SelfSigned: *tls.SelfSigned,
			CertFile:   *tls.CertFile,
			KeyFile:    *tls.KeyFile,
		},
		Docker: config.DockerSettings{
			Enabled:            *docker.Enabled,
			AllowedContainers:  append([]string{}, (*docker.AllowedContainers)...),
			AllowAllContainers: *docker.AllowAllContainers,
		},
	}, nil
}

func adminOnly(w http.ResponseWriter, r *http.Request) bool {
	if auth.IsAdmin(approval.RoleFrom(r.Context())) {
		return true
	}
	writeError(w, http.StatusForbidden, codeAdminRequired, "administrator role required")
	return false
}

func decodeStrict(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain a single JSON object")
		}
		return err
	}
	return nil
}

func remoteAddr(raw string) netip.Addr {
	if addrPort, err := netip.ParseAddrPort(raw); err == nil {
		return addrPort.Addr().Unmap()
	}
	if addr, err := netip.ParseAddr(raw); err == nil {
		return addr.Unmap()
	}
	return netip.Addr{}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}
