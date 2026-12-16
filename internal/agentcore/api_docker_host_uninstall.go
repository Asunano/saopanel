package agentcore

import (
	"net/http"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const apiPathDockerHostUninstall = "/v1/docker/host/uninstall"

func init() { writeToolMethod[apiToolDockerHostUninstall] = http.MethodPost }

// dockerHostUninstallRequest repeats the operator phrase and the data switch.
// keep_data is a pointer: an omitted field means keep (the safe default), and
// only an explicit false deletes /var/lib/docker.
type dockerHostUninstallRequest struct {
	Confirm  string `json:"confirm"`
	KeepData *bool  `json:"keep_data"`
}

// handleDockerHostUninstall answers POST /v1/docker/host/uninstall. It is
// destructive: the approval gate requires the confirm field before the token is
// consumed, and the installer checks the same phrase again.
func (s *APIServer) handleDockerHostUninstall(w http.ResponseWriter, r *http.Request, rid string) {
	var req dockerHostUninstallRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	keepData := dockerUninstallKeepData(req.KeepData)
	data, err := mgr.Do(r.Context(), protocol.DockerManageRequest{
		Action:  protocol.DockerActionHostUninstall,
		Confirm: req.Confirm, KeepData: req.KeepData,
	})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.engine.uninstall", apiToolDockerHostUninstall, "host",
		map[string]any{"keep_data": keepData})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// dockerUninstallKeepData applies the safe default: an absent switch keeps the
// data. The explicit false is the only value that deletes /var/lib/docker.
func dockerUninstallKeepData(value *bool) bool {
	return value == nil || *value
}
