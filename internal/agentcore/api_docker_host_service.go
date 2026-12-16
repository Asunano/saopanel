package agentcore

import (
	"net/http"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

func init() { writeToolMethod[apiToolDockerHostService] = http.MethodPost }

// handleDockerHostService runs one fixed service verb. The route is
// destructive because stopping the daemon stops every container unless
// live-restore is enabled; start shares the gate so the three verbs keep one
// tool, one risk row and one confirm rule.
func (s *APIServer) handleDockerHostService(w http.ResponseWriter, r *http.Request, rid string) {
	var req dockerHostServiceRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	data, err := mgr.Do(r.Context(), protocol.DockerManageRequest{
		Action: protocol.DockerActionHostService, ServiceAction: req.ServiceAction,
		Confirm: req.Confirm,
	})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.service."+req.ServiceAction, apiToolDockerHostService, "service",
		map[string]any{"service": dockerServiceName})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// dockerHostServiceRequest is the closed body: one verb and its phrase.
type dockerHostServiceRequest struct {
	ServiceAction string `json:"service_action"`
	Confirm       string `json:"confirm"`
}
