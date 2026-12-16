package agentcore

import (
	"net/http"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathDockerHost        = "/v1/docker/host"
	apiPathDockerHostService = "/v1/docker/host/service"

	// The four host writes outlive the server's 30s WriteTimeout: a service
	// verb waits for the unit, a mirror write restarts and verifies, an
	// uninstall purges packages. Each deadline covers the agent's own budget
	// for the action plus a margin, so the panel's larger budget is the one
	// that decides a timeout and the answer is never cut off mid-flight.
	dockerHostInstallDeadline   = 120 * time.Second
	dockerHostMirrorDeadline    = 180 * time.Second
	dockerHostServiceDeadline   = 150 * time.Second
	dockerHostUninstallDeadline = 400 * time.Second
)

// handleDockerHost answers GET /v1/docker/host: the host installer's status,
// not a mutation. The install POST stays outside v1 until its confirm contract
// is pinned down.
func (s *APIServer) handleDockerHost(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	data, err := mgr.Do(r.Context(), protocol.DockerManageRequest{Action: protocol.DockerActionHost})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// routeDockerHostSurface owns the four host-provisioning paths. They are kept
// together because api_docker.go is at the file budget and because every one of
// them bypasses the daemon: the installer answers while Docker is missing.
func (s *APIServer) routeDockerHostSurface(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.URL.Path {
	case apiPathDockerHost:
		if !requireGET(w, r, rid) {
			return
		}
		s.handleDockerHost(w, r, rid)
	case apiPathDockerHostInstall:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return
		}
		extendWriteDeadline(w, dockerHostInstallDeadline)
		s.runWrite(w, r, apiToolDockerHostInstall, rid, s.handleDockerHostInstall)
	case apiPathDockerHostMirror:
		if r.Method != http.MethodPut {
			writeMethodNotAllowed(w, rid, http.MethodPut)
			return
		}
		extendWriteDeadline(w, dockerHostMirrorDeadline)
		s.runWrite(w, r, apiToolDockerHostMirror, rid, s.handleDockerHostMirror)
	case apiPathDockerHostUninstall:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return
		}
		extendWriteDeadline(w, dockerHostUninstallDeadline)
		s.runWrite(w, r, apiToolDockerHostUninstall, rid, s.handleDockerHostUninstall)
	case apiPathDockerHostService:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return
		}
		extendWriteDeadline(w, dockerHostServiceDeadline)
		s.runWrite(w, r, apiToolDockerHostService, rid, s.handleDockerHostService)
	}
}

// handleDockerHostService runs one fixed service verb. This is not a docker.manage
// AI tool: an operator clicks it, and the route's approval is destructive because
// stopping the daemon stops every container unless live-restore is enabled.
