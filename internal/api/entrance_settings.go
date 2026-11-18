package api

import (
	"net/http"

	"saopanel/internal/gate"
)

// entranceResponse is the settings page's view of the gate. gate_ttl is sent
// both as a duration string and in seconds so the SPA does not need a parser.
type entranceResponse struct {
	Enabled    bool   `json:"enabled"`
	Path       string `json:"path"`
	PathEpoch  int    `json:"path_epoch"`
	GateTTLSec int    `json:"gate_ttl_sec"`
	GateTTL    string `json:"gate_ttl"`
}

func (o Options) entranceState() entranceResponse {
	ttl := o.Gate.TTL()
	return entranceResponse{
		Enabled:    o.Gate.Enabled(),
		Path:       o.Gate.Path(),
		PathEpoch:  o.Gate.Epoch(),
		GateTTLSec: int(ttl.Seconds()),
		GateTTL:    gate.FormatTTL(ttl),
	}
}

func (o Options) handleEntranceGet(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	writeJSON(w, http.StatusOK, o.entranceState())
}

// handleEntrancePut changes the switch and the lifetime. The path itself is not
// settable: it has exactly one way to change (reset), so there is one place
// that increments the epoch and invalidates every cookie.
func (o Options) handleEntrancePut(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	var in struct {
		Enabled *bool   `json:"enabled"`
		GateTTL *string `json:"gate_ttl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if in.GateTTL != nil {
		d, err := gate.ParseTTL(*in.GateTTL)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
			return
		}
		if err := o.Gate.SetTTL(d); err != nil {
			o.Logger.Error("set gate ttl", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "cannot save gate_ttl")
			return
		}
	}
	if in.Enabled != nil {
		if err := o.Gate.SetEnabled(*in.Enabled); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, o.entranceState())
}

func (o Options) handleEntranceReset(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	path, err := o.Gate.Reset()
	if err != nil {
		o.Logger.Error("reset entrance", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot reset the entrance")
		return
	}
	// The admin who clicked reset keeps working: hand them a cookie for the new
	// epoch. Every other device's gate cookie is now invalid, which is the
	// point of the reset.
	o.issueGate(w, r)
	resp := o.entranceState()
	writeJSON(w, http.StatusOK, resp)
	o.Logger.Info("entrance reset", "path_len", len(path), "epoch", resp.PathEpoch)
}
