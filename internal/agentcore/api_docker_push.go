package agentcore

// P4a-9: the registry push triple on the agent API.
//
// Served here: POST /v1/images/push starts one push and answers 202 with its
// initial DockerPushProgress, GET /v1/images/push/status returns the current
// progress without an approval, and POST /v1/images/push/cancel stops the
// running push (200) or reports that there is nothing to stop (409). The push
// manager itself (docker_push.go) already owns the one-at-a-time rule and the
// progress state; this file only validates the body, routes writes through
// runWrite, and keeps the registry credential out of responses, audit rows and
// error text.
//
// The action strings are the protocol's existing async triple: image.push is
// the start, push.status and push.cancel are the two follow-ups. The approval
// ids are docker.image.push and docker.image.push.cancel, both risk=write: a
// push creates a registry artifact but does not remove local state.

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathImagesPush       = apiPathImages + "/push"
	apiPathImagesPushStatus = apiPathImagesPush + "/status"
	apiPathImagesPushCancel = apiPathImagesPush + "/cancel"
)

// The two credential-like shapes redacted even when the handler no longer has
// the submitted password (status and cancel carry no body). The exact password
// from a start request is replaced separately.
var (
	dockerPushUserinfoPattern = regexp.MustCompile(`//[^/@\s]+@`)
	dockerPushSecretPattern   = regexp.MustCompile(
		`(?i)(password|passwd|pwd|token|secret)("?\s*[:=]\s*"?)([^\s,;&"'}\]]+)`)
)

// routeDockerPushStart owns POST /v1/images/push. The backend gate runs before
// runWrite, exactly like the pull/tag routes, so a node without a manager
// answers 503 instead of an approval failure.
func (s *APIServer) routeDockerPushStart(w http.ResponseWriter, r *http.Request, rid string) {
	s.routeDockerPushWrite(w, r, rid, apiToolDockerImagePush, s.handleDockerPushStart)
}

// routeDockerPushCancel owns POST /v1/images/push/cancel. Cancelling is a
// write-class action: it changes the state of a running operation.
func (s *APIServer) routeDockerPushCancel(w http.ResponseWriter, r *http.Request, rid string) {
	s.routeDockerPushWrite(w, r, rid, apiToolDockerImagePushCancel, s.handleDockerPushCancel)
}

// routeDockerPushWrite is the shared method/backend/approval pipeline.
func (s *APIServer) routeDockerPushWrite(w http.ResponseWriter, r *http.Request,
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

// handleDockerPushStart answers POST /v1/images/push with
// {"reference":"...","username":"...","password":"..."}. The manager is
// started synchronously (it only records the state and launches the upload),
// so the 202 body is the first progress snapshot; polling continues through
// GET /v1/images/push/status.
func (s *APIServer) handleDockerPushStart(w http.ResponseWriter, r *http.Request, rid string) {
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
		Action: protocol.DockerActionImagePush, Reference: body.Reference,
		Username: body.Username, Password: body.Password,
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, sanitizeDockerPushError(err, req.Password))
		return
	}
	progress, err := s.dockerPushRun(r, mgr, req, req.Password)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	// The audit row names the image and the registry host; the credential is
	// never passed to the audit helper.
	s.emitActionAudit(r, "docker.image.push", apiToolDockerImagePush,
		progress.Reference, map[string]any{"registry": progress.Registry})
	writeAPIJSON(w, http.StatusAccepted,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// handleDockerPushStatus answers GET /v1/images/push/status. It is a read, so
// it carries no approval; the backend still owns the one progress slot.
func (s *APIServer) handleDockerPushStatus(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	progress, err := s.dockerPushRun(r, mgr,
		protocol.DockerManageRequest{Action: protocol.DockerActionPushStatus})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// handleDockerPushCancel answers POST /v1/images/push/cancel. With no running
// push the manager answers a coded conflict, which maps to 409; a successful
// cancel returns the state that is being canceled (the async runner writes the
// final canceled snapshot).
func (s *APIServer) handleDockerPushCancel(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	progress, err := s.dockerPushRun(r, mgr,
		protocol.DockerManageRequest{Action: protocol.DockerActionPushCancel})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.image.push.cancel", apiToolDockerImagePushCancel,
		progress.Reference, nil)
	writeAPIJSON(w, http.StatusOK,
		agentapi.Envelope{OK: true, Data: progress, RequestID: rid})
}

// dockerPushRun dispatches one push action and normalises the backend's answer.
// secrets are values from this request that must not survive into the error or
// progress text; status/cancel pass none because they have no body.
func (s *APIServer) dockerPushRun(r *http.Request, mgr dockerManager,
	req protocol.DockerManageRequest, secrets ...string) (protocol.DockerPushProgress, error) {
	ctx, cancel := dockerActionContext(r.Context(), req.Action)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		return protocol.DockerPushProgress{}, sanitizeDockerPushError(err, secrets...)
	}
	progress, ok := dockerPushProgress(data)
	if !ok {
		return protocol.DockerPushProgress{}, dockerctl.Coded(protocol.CodeDockerError,
			"镜像推送进度无效")
	}
	progress = sanitizeDockerPushProgress(progress, secrets...)
	return progress, nil
}

// dockerPushProgress accepts the value and pointer shapes a backend may return;
// the production manager returns the value.
func dockerPushProgress(data any) (protocol.DockerPushProgress, bool) {
	switch value := data.(type) {
	case protocol.DockerPushProgress:
		return value, true
	case *protocol.DockerPushProgress:
		if value != nil {
			return *value, true
		}
	}
	return protocol.DockerPushProgress{}, false
}

// sanitizeDockerPushProgress keeps a credential out of the polled state. The
// exact password from a start request is replaced first; the generic patterns
// cover a status response where the handler no longer has that value.
func sanitizeDockerPushProgress(progress protocol.DockerPushProgress,
	secrets ...string) protocol.DockerPushProgress {
	progress.Error = sanitizeDockerPushText(progress.Error, secrets...)
	progress.Status = sanitizeDockerPushText(progress.Status, secrets...)
	return progress
}

// sanitizeDockerPushError preserves the dockerctl code while replacing any
// credential in the message. An unclassified error keeps its text unless a
// secret or credential-shaped value was found, so context deadlines and other
// typed failures are not rewritten needlessly.
func sanitizeDockerPushError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	clean := sanitizeDockerPushText(err.Error(), secrets...)
	if clean == err.Error() {
		return err
	}
	if code := dockerctl.CodeOf(err); code != "" {
		return dockerctl.Coded(code, clean)
	}
	return errors.New(clean)
}

// sanitizeDockerPushText removes this request's password plus the common
// credential spellings an engine or registry error may carry. It is applied to
// error and progress text, never to an image reference.
func sanitizeDockerPushText(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	text = dockerPushUserinfoPattern.ReplaceAllString(text, "//***@")
	text = dockerPushSecretPattern.ReplaceAllString(text, "${1}${2}***")
	return text
}
