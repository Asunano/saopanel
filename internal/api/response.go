package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// errorEnvelope mirrors invoke.Envelope's error shape so clients parse one
// format for both transport and tool errors (01 §4.1).
type errorEnvelope struct {
	OK    bool      `json:"ok"`
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// The writer-lease conflict is the one error the client can act on without
	// a second request: the current holder, epoch and expiry travel with it
	// (P8-4). Omitted for every other error, so existing bodies are unchanged.
	NodeID        string `json:"node_id,omitempty"`
	HolderPanelID string `json:"holder_panel_id,omitempty"`
	Epoch         int64  `json:"epoch,omitempty"`
	ExpiresAt     string `json:"expires_at,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Headers are already sent; only logging is possible here.
		slog.Error("write json response", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{OK: false, Error: errorBody{Code: code, Message: message}})
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "no such endpoint: "+r.URL.Path)
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed: "+r.Method)
}
