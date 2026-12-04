package docker

import (
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type installRequest struct {
	Confirm string `json:"confirm"`
}

// handleHost is admin-only and answers while the module is disabled: it is the
// call the page makes before anything else, to decide whether to show the
// install button or the container tabs.
func (m *Module) handleHost(w http.ResponseWriter, r *http.Request) {
	if !dockerAdmin(w, r) {
		return
	}
	out, err := m.hostStatus(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleInstall(w http.ResponseWriter, r *http.Request) {
	if !dockerAdmin(w, r) {
		return
	}
	var body installRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"安装请求无效："+err.Error()))
		return
	}
	out, err := m.installDocker(r.Context(), body.Confirm)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	// 202: the plan has started on the node; the page polls /host for progress.
	writeJSON(w, http.StatusAccepted, out)
}
