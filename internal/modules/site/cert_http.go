package site

// The certificate endpoints. The browser never sends a key, a path or an
// ACME directory: issue and renew are verbs on a site id, and the settings
// endpoint only carries two switches.

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleCertStatus(w http.ResponseWriter, r *http.Request) {
	view, err := m.Certificate(r.Context(), pathID(r))
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cert": view})
}

func (m *Module) handleCertIssue(w http.ResponseWriter, r *http.Request) {
	view, err := m.IssueCertificate(r.Context(), pathID(r), "panel", "site.ssl.issue")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cert": view})
}

func (m *Module) handleCertRenew(w http.ResponseWriter, r *http.Request) {
	view, err := m.RenewCertificate(r.Context(), pathID(r), "panel", "site.ssl.renew")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cert": view})
}

func (m *Module) handleCertSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ForceHTTPS bool `json:"force_https"`
		HSTS       bool `json:"hsts"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	view, err := m.UpdateCertificateSettings(r.Context(), pathID(r),
		in.ForceHTTPS, in.HSTS, "panel", "site.ssl.settings")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cert": view})
}
