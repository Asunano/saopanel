package agentcore

import (
	"net/http"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const apiPathDockerHostInstall = "/v1/docker/host/install"

// dockerHostInstallConfirm is the ASCII token the install body must repeat. The
// installer core guards its own plan with dockerConfirmToken (the phrase the
// legacy docker.manage path sends), so the handler checks the wire token here
// and hands the core the token it knows; otherwise a valid v1 request would
// reach the core with a phrase it rejects.
const dockerHostInstallConfirm = "install"

func init() { writeToolMethod[apiToolDockerHostInstall] = http.MethodPost }

type dockerHostInstallRequest struct {
	Confirm string `json:"confirm"`
	// Optional mirror settings written between the packages and the service
	// start. They use the same array-or-string shape as the settings route.
	RegistryMirrors    dockerStringList `json:"registry_mirrors"`
	InsecureRegistries dockerStringList `json:"insecure_registries"`
	HTTPProxy          string           `json:"http_proxy"`
	HTTPSProxy         string           `json:"https_proxy"`
	NoProxy            string           `json:"no_proxy"`
}

// handleDockerHostInstall starts the host Docker installer. It is a destructive
// write: the body must repeat "install" and the approval tool is dedicated.
func (s *APIServer) handleDockerHostInstall(w http.ResponseWriter, r *http.Request, rid string) {
	var req dockerHostInstallRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	if req.Confirm != dockerHostInstallConfirm {
		writeConfirmError(w, rid, "confirm_mismatch", `confirm must be "install"`)
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	// The wire contract is checked above and bound by the approval hash; what
	// crosses into the installer is the core's own confirm token, not the wire
	// value the core has never accepted.
	data, err := mgr.Do(r.Context(), protocol.DockerManageRequest{
		Action: protocol.DockerActionHostInstall, Confirm: dockerConfirmToken,
		RegistryMirrors:    []string(req.RegistryMirrors),
		InsecureRegistries: []string(req.InsecureRegistries),
		HTTPProxy:          req.HTTPProxy, HTTPSProxy: req.HTTPSProxy, NoProxy: req.NoProxy,
	})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}
