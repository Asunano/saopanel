package security

import (
	"encoding/json"
	"net/http"

	"saopanel/internal/core/approval"
)

// HTTP serves the read-only security endpoints under /api/security/. Every
// endpoint is administrator-only; an ordinary session gets a stable 403.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ports", m.handlePorts)
	mux.HandleFunc("GET /ssh/audit", m.handleSSH)
	mux.HandleFunc("GET /baseline", m.handleBaseline)
	mux.HandleFunc("GET /firewall/status", m.handleFirewall)
	mux.HandleFunc("GET /firewall/rules", m.handleFirewallRules)
	mux.HandleFunc("POST /firewall/rules", m.handleFirewallRules)
	mux.HandleFunc("GET /firewall/changes/{id}", m.handleFirewallChange)
	mux.HandleFunc("POST /firewall/changes/{id}/undo", m.handleFirewallUndo)
	mux.HandleFunc("POST /ssh/harden", m.handleSSHHarden)
	return mux
}

func (m *Module) handlePorts(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, m.Ports(r.Context()))
}

func (m *Module) handleSSH(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, m.SSHAudit(r.Context()))
}

func (m *Module) handleBaseline(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, m.Baseline(r.Context()))
}

func (m *Module) handleFirewall(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, m.FirewallStatus(r.Context()))
}

func securityAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, CodeAdminRequired, "administrator role required")
	return false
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
