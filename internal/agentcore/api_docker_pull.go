package agentcore

// P4a-8: the asynchronous image pull triple on the agent API.
//
// Served here: POST /v1/images/pull/start starts one pull and answers 202 with
// its initial DockerPullProgress, GET /v1/images/pull/status returns the
// current progress without an approval, and POST /v1/images/pull/cancel stops
// the running pull (200) or reports that there is nothing to stop (409). The
// synchronous POST /v1/images/pull remains for callers that can wait for the
// final DockerPullResult; both routes share the pullManager's single slot.
//
// The action strings are the protocol's async triple: pull.start is the start,
// pull.status and pull.cancel are the follow-ups. The approval ids are
// docker.image.pull (shared with the sync pull; a token binds the method and
// target, so the two routes cannot spend each other's tokens) and
// docker.image.pull.cancel, both risk=write.

import (
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathImagesPull       = apiPathImages + "/pull"
	apiPathImagesPullStart  = apiPathImagesPull + "/start"
	apiPathImagesPullStatus = apiPathImagesPull + "/status"
	apiPathImagesPullCancel = apiPathImagesPull + "/cancel"
)

// routeDockerPullStart owns POST /v1/images/pull/start.
func (s *APIServer) routeDockerPullStart(w http.ResponseWriter, r *http.Request, rid string) {
	s.routeDockerPullWrite(w, r, rid, apiToolDockerImagePull, s.handleDockerPullStart)
}

// routeDockerPullCancel owns POST /v1/images/pull/cancel. Cancelling is a
// write-class action: it changes the state of a running operation.
func (s *APIServer) routeDockerPullCancel(w http.ResponseWriter, r *http.Request, rid string) {
	s.routeDockerPullWrite(w, r, rid, apiToolDockerImagePullCancel, s.handleDockerPullCancel)
}

// routeDockerPullWrite is the shared method/backend/approval pipeline.
func (s *APIServer) routeDockerPullWrite(w http.ResponseWriter, r *http.Request,
	rid, tool string, handler apiWriteHandler) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, tool, rid, handler)
}

// handleDockerPullStart answers POST /v1/images/pull/start with
// {"reference":"..."}. The manager records the state and launches the pull, so
// the 202 body is the first progress snapshot; polling continues through
// GET /v1/images/pull/status.
func (s *APIServer) handleDockerPullStart(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	var body struct {
		Reference string `json:"reference,omitempty"`
		Username  string `json:"username,omitempty"`
		Password  string `json:"password,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	req := protocol.DockerManageRequest{
		Action: protocol.DockerActionPullStart, Reference: body.Reference,
		Username: body.Username, Password: body.Password,
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	progress, err := s.dockerPullRun(r, mgr, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.image.pull.start", apiToolDockerImagePull,
		progress.Reference, nil)
	writeAPIJSON(w, http.StatusAccepted,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// handleDockerPullStatus answers GET /v1/images/pull/status. It is a read, so
// it carries no approval; the manager answers its last snapshot (or the zero
// value when this process has not pulled anything).
func (s *APIServer) handleDockerPullStatus(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	progress, err := s.dockerPullRun(r, mgr,
		protocol.DockerManageRequest{Action: protocol.DockerActionPullStatus})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// handleDockerPullCancel answers POST /v1/images/pull/cancel. With no running
// pull the manager answers a coded conflict, which maps to 409; a successful
// cancel returns the state that is being canceled.
func (s *APIServer) handleDockerPullCancel(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	progress, err := s.dockerPullRun(r, mgr,
		protocol.DockerManageRequest{Action: protocol.DockerActionPullCancel})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.image.pull.cancel", apiToolDockerImagePullCancel,
		progress.Reference, nil)
	writeAPIJSON(w, http.StatusOK,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// dockerPullRun dispatches one pull action and normalises the backend's answer.
func (s *APIServer) dockerPullRun(r *http.Request, mgr dockerManager,
	req protocol.DockerManageRequest) (protocol.DockerPullProgress, error) {
	ctx, cancel := dockerActionContext(r.Context(), req.Action)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		return protocol.DockerPullProgress{}, err
	}
	progress, ok := dockerPullProgress(data)
	if !ok {
		return protocol.DockerPullProgress{}, dockerctl.Coded(protocol.CodeDockerError,
			"镜像拉取进度无效")
	}
	return progress, nil
}

// dockerPullProgress accepts the value and pointer shapes a backend may return;
// the production manager returns the value.
func dockerPullProgress(data any) (protocol.DockerPullProgress, bool) {
	switch value := data.(type) {
	case protocol.DockerPullProgress:
		return value, true
	case *protocol.DockerPullProgress:
		if value != nil {
			return *value, true
		}
	}
	return protocol.DockerPullProgress{}, false
}
