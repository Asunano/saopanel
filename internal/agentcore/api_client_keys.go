package agentcore

import (
	"encoding/json"
	"net/http"

	"saopanel/pkg/agentapi"
)

const apiPathClientKeys = "/v1/client-keys"

func staticAdmin(r *http.Request) bool {
	id, ok := r.Context().Value(apiIdentityKey{}).(APIIdentity)
	return ok && id.Auth == "static"
}

func (s *APIServer) handleClientKeysGet(w http.ResponseWriter, r *http.Request, rid string) {
	if !staticAdmin(r) {
		writeAPIError(w, http.StatusForbidden, "scope_denied", "the static local-admin token is required", rid)
		return
	}
	if s.auth == nil || s.auth.trust == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "trust_unavailable", "client trust is not configured", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: s.auth.trust.Records(), RequestID: rid})
}

func (s *APIServer) handleClientKeysPut(w http.ResponseWriter, r *http.Request, rid string) {
	if !staticAdmin(r) {
		writeAPIError(w, http.StatusForbidden, "scope_denied", "the static local-admin token is required", rid)
		return
	}
	if s.auth == nil || s.auth.trust == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "trust_unavailable", "client trust is not configured", rid)
		return
	}
	var records []clientKeyRecord
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&records); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid client keys: "+err.Error(), rid)
		return
	}
	if err := s.auth.trust.Replace(records); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error(), rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: s.auth.trust.Records(), RequestID: rid})
}

func (s *APIServer) routeClientKeys(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path != apiPathClientKeys {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleClientKeysGet(w, r, rid)
	case http.MethodPut:
		s.handleClientKeysPut(w, r, rid)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, PUT")
	}
	return true
}
