package agentcore

import (
	"encoding/json"
	"net/http"

	"saopanel/internal/config"
	"saopanel/internal/loglife"
	"saopanel/pkg/agentapi"
)

const (
	apiPathLogsLifecycle    = "/v1/logs/lifecycle"
	apiPathLogsLifecycleRun = "/v1/logs/lifecycle/run"
)

func init() {
	writeToolMethod[apiToolLogsLifecyclePut] = http.MethodPut
	writeToolMethod[apiToolLogsLifecycleRun] = http.MethodPost
}

func (s *APIServer) lifecycleOr503(w http.ResponseWriter, rid string) *loglife.Manager {
	if s.logLife == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "lifecycle_unavailable",
			"log lifecycle is not configured on this agent", rid)
		return nil
	}
	return s.logLife
}

func (s *APIServer) handleLogsLifecycleGet(w http.ResponseWriter, r *http.Request, rid string) {
	mgr := s.lifecycleOr503(w, rid)
	if mgr == nil {
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: mgr.Status(), RequestID: rid})
}

func (s *APIServer) handleLogsLifecyclePut(w http.ResponseWriter, r *http.Request, rid string) {
	mgr := s.lifecycleOr503(w, rid)
	if mgr == nil {
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var in config.LogLifecycleSettings
	if err := dec.Decode(&in); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid",
			"invalid lifecycle policy: "+err.Error(), rid)
		return
	}
	if err := mgr.Update(in); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error(), rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: mgr.Status(), RequestID: rid})
}

func (s *APIServer) handleLogsLifecycleRun(w http.ResponseWriter, r *http.Request, rid string) {
	mgr := s.lifecycleOr503(w, rid)
	if mgr == nil {
		return
	}
	report, err := mgr.Run(r.Context())
	if err != nil {
		if err == loglife.ErrBusy {
			writeAPIError(w, http.StatusConflict, "args_invalid", "a rotation run is already in progress", rid)
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal", err.Error(), rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: report, RequestID: rid})
}

func (s *APIServer) routeLogsLifecycle(w http.ResponseWriter, r *http.Request, rid string) bool {
	if s.routePanelBackups(w, r, rid) {
		return true
	}
	switch r.URL.Path {
	case apiPathLogsLifecycle:
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.handleLogsLifecycleGet(w, r, rid)
		case http.MethodPut:
			s.runWrite(w, r, apiToolLogsLifecyclePut, rid, s.handleLogsLifecyclePut)
		default:
			writeMethodNotAllowed(w, rid, "GET, HEAD, PUT")
		}
		return true
	case apiPathLogsLifecycleRun:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.runWrite(w, r, apiToolLogsLifecycleRun, rid, s.handleLogsLifecycleRun)
		return true
	}
	return false
}
