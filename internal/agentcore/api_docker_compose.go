package agentcore

// P4a-7c: compose projects as panel-owned files (docs/design/agent-api.md §9.9).
// Served here: GET /v1/compose, /{project}/file and /{project}/logs?tail=,
// PUT /v1/compose/{project} with {"yaml"}, POST /{project}/apply, and the
// project-wide member actions POST /{project}/up|down?confirm=. Execution stays
// in the fixed docker.manage backend (docker_tool.go -> composeDo); this file
// only shapes the protocol request, routes the writes through the shared
// method -> idempotency -> approval pipeline and maps dockerctl codes.
//
// Save, apply and up are docker.compose (write); down is docker.compose.down
// (destructive) and repeats the path's project in the query's confirm.
// writeToolMethod maps one tool to one method and docker.compose serves PUT
// (save) and POST (apply/up), so the routes enter runComposeWrite, the
// explicit-method form of runWrite (the same shape as cron.write).
//
// up/down are the label-level member actions: compose.up starts stopped members
// and compose.down stops running ones. Neither rewrites, removes or restarts a
// container, network or volume, and neither touches the panel's stored file.
// Project removal (DELETE /v1/compose/{project}, compose.remove) is a different
// tool and lives in api_docker_compose_remove.go.
//
// dockerctl's ComposeAction repeats the project as its typed confirmation for
// both verbs, so up validates ?confirm= too; the query, not a body, is what the
// approval hash and the §4.7 gate see, exactly like a container DELETE.
//
// save also starts the project: compose.save writes the file and runs `up -d`.
// apply starts an existing file. All five wait for the CLI inline: the HTTP
// server's apiRequestTimeout (30s) bounds the response and dockerctl.Timeout
// answers docker_timeout (504) at 20s first, so a slow `up -d` is a retryable
// timeout rather than a dead connection.
//
// A compose file is bounded twice. This surface refuses anything above
// composeYAMLMaxBytes (1 MiB, the agent's request bound) with 413
// payload_too_large before the body is parsed; dockerctl then re-validates the
// document against its own 128 KiB storage bound (MaxComposeFile), so a document
// between the two bounds answers 422 docker_compose_invalid. The panel must read
// the smaller bound from its own copy of the contract.
//
// The file policy only refuses an unusable document or a relative path that
// escapes the project directory. Privileged mode, capabilities, devices, host
// namespaces, the Docker socket and host binds are accepted; the save result
// and the project list carry them as `warnings` so the UI can show the risk
// without a rejection.

import (
	"context"
	"net/http"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathCompose = "/v1/compose"

	// composeYAMLMaxBytes is this surface's bound on one compose file body. It
	// is the agent's 1 MiB request bound (maxRequestBytes), so a document can
	// never be larger than the request that carries it; the check below is what
	// still holds for a chunked body, whose length the transport did not declare.
	composeYAMLMaxBytes = 1 << 20

	// composeBodyMaxBytes is the largest JSON body this file reads. The
	// approval and idempotency stages already buffer a write body up to
	// maxFileWriteBytes, so this is their bound rather than a new one.
	composeBodyMaxBytes = maxFileWriteBytes
)

// routeCompose dispatches /v1/compose. Every path under the prefix is claimed,
// so a deeper or malformed one cannot fall through to another surface's 404.
func (s *APIServer) routeCompose(w http.ResponseWriter, r *http.Request, rid string) {
	if r.URL.Path == apiPathComposeStorage &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if requireGET(w, r, rid) {
			s.handleComposeStorage(w, r, rid)
		}
		return
	}
	if r.URL.Path == apiPathCompose {
		if requireGET(w, r, rid) {
			s.handleComposeList(w, r, rid)
		}
		return
	}
	segs, ok := composePathSegments(r.URL.Path)
	switch {
	case ok && len(segs) == 1 && validComposeProjectSegment(segs[0]):
		s.routeComposeProject(w, r, rid, segs[0])
	case ok && len(segs) == 2 && validComposeProjectSegment(segs[0]):
		s.routeComposeVerb(w, r, rid, segs[0], segs[1])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeComposeVerb owns /v1/compose/{project}/{verb}. An unknown verb is 404:
// the endpoint does not exist, so it is not a protocol 422.
func (s *APIServer) routeComposeVerb(w http.ResponseWriter, r *http.Request,
	rid, project, verb string) {
	switch verb {
	case "file":
		if requireGET(w, r, rid) {
			s.handleComposeFile(w, r, rid, project)
		}
	case "logs":
		if requireGET(w, r, rid) {
			s.handleComposeLogs(w, r, rid, project)
		}
	case "apply":
		s.routeComposePost(w, r, rid, apiToolDockerCompose,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeApply(w, r, rid, project)
			})
	case "up":
		s.routeComposePost(w, r, rid, apiToolDockerCompose,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeUp(w, r, rid, project)
			})
	case "down":
		s.routeComposePost(w, r, rid, apiToolDockerComposeDown,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeDown(w, r, rid, project)
			})
	case "pull":
		s.routeComposePost(w, r, rid, apiToolDockerCompose,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeSimple(w, r, rid, project, protocol.DockerActionComposePull)
			})
	case "restart":
		s.routeComposePost(w, r, rid, apiToolDockerCompose,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeSimple(w, r, rid, project, protocol.DockerActionComposeRestart)
			})
	case "backup":
		s.routeComposePost(w, r, rid, apiToolDockerCompose,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeSimple(w, r, rid, project, protocol.DockerActionComposeBackup)
			})
	case "rebuild":
		s.routeComposePost(w, r, rid, apiToolDockerComposeRebuild,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeRebuild(w, r, rid, project)
			})
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeComposeSave owns the PUT half of /v1/compose/{project}: save the file
// and start it. routeComposeProject (api_docker_compose_remove.go) picks the
// method. The backend gate runs before runComposeWrite, so a node without a
// manager answers 503 instead of an approval failure.
func (s *APIServer) routeComposeSave(w http.ResponseWriter, r *http.Request, rid, project string) {
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runComposeWrite(w, r, apiToolDockerCompose, http.MethodPut, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleComposeSave(w, r, rid, project)
		})
}

// routeComposePost runs one POST verb through the backend gate and then
// runComposeWrite.
func (s *APIServer) routeComposePost(w http.ResponseWriter, r *http.Request,
	rid, tool string, handler apiWriteHandler) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runComposeWrite(w, r, tool, http.MethodPost, rid, handler)
}

// runComposeWrite is runWrite with an explicit method. docker.compose serves two
// methods and the shared writeToolMethod table maps one tool to one method.
func (s *APIServer) runComposeWrite(w http.ResponseWriter, r *http.Request,
	tool, method, rid string, handler apiWriteHandler) {
	if !requireWriteMethod(w, r, method, rid) {
		return
	}
	pending, ok := s.beginIdempotent(w, r, rid)
	if !ok {
		return
	}
	if !s.requireApproval(w, r, tool, rid) {
		s.abortIdempotent(context.Background(), pending)
		return
	}
	if pending == nil {
		handler(w, r, rid)
		return
	}
	done := false
	defer func() {
		if !done {
			// The handler panicked or returned early. Drop the placeholder so
			// the client may retry instead of waiting for the 24h TTL.
			s.abortIdempotent(context.Background(), pending)
		}
	}()
	cap := newIdemCapture()
	handler(cap, r, rid)
	s.finishIdempotent(w, cap, pending, rid)
	done = true
}

// handleComposeList answers GET /v1/compose.
func (s *APIServer) handleComposeList(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeComposeResult(w, r, rid,
		protocol.DockerManageRequest{Action: protocol.DockerActionCompose})
}

// handleComposeFile answers GET /v1/compose/{project}/file. Only the panel's own
// tree is readable; a project discovered from container labels has no file.
func (s *APIServer) handleComposeFile(w http.ResponseWriter, r *http.Request, rid, project string) {
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeFile, Project: project,
	})
}

// handleComposeLogs answers GET /v1/compose/{project}/logs?tail=. An absent tail
// keeps dockerctl's default and an invalid one is 422.
func (s *APIServer) handleComposeLogs(w http.ResponseWriter, r *http.Request, rid, project string) {
	tail, err := dockerctl.NormalizeTail(r.URL.Query().Get("tail"))
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeLogs, Project: project, Tail: tail,
	})
}

// handleComposeSave answers PUT /v1/compose/{project} with a {"yaml"} body.
// dockerctl parses the document and decides whether it is storable; this handler
// only bounds its size and rejects unknown JSON fields.
func (s *APIServer) handleComposeSave(w http.ResponseWriter, r *http.Request, rid, project string) {
	var body struct {
		YAML string `json:"yaml,omitempty"`
		// Env is the optional .env body; empty means "keep the existing file".
		Env string `json:"env,omitempty"`
		// Up is optional. Absent keeps the historical save-and-start behaviour;
		// false stores the file without running `up -d`.
		Up *bool `json:"up,omitempty"`
		// ProjectDir is an optional custom absolute directory. Empty keeps an
		// existing mapping or the default root.
		ProjectDir string `json:"project_dir,omitempty"`
		// Pull asks for `compose pull` before `up`; it is ignored on save-only.
		Pull bool `json:"pull,omitempty"`
	}
	if !readComposeJSON(w, r, rid, &body) {
		return
	}
	if len(body.YAML) > composeYAMLMaxBytes {
		writePayloadTooLarge(w, rid, "compose 文件超过 1 MiB")
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: project, YAML: body.YAML,
		Env: body.Env, Up: body.Up, ProjectDir: body.ProjectDir, Pull: body.Pull,
	})
}

// handleComposeApply answers POST /v1/compose/{project}/apply. It starts the
// stored file without rewriting it, so it accepts only an empty body.
func (s *APIServer) handleComposeApply(w http.ResponseWriter, r *http.Request, rid, project string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeApply, Project: project,
	})
}

// handleComposeUp answers POST /v1/compose/{project}/up?confirm=. It starts the
// project's stopped members; it neither rewrites nor removes the stored file.
// dockerctl requires the project as the typed confirmation for both verbs, so up
// checks ?confirm= as well even though it is write-class, not destructive.
func (s *APIServer) handleComposeUp(w http.ResponseWriter, r *http.Request, rid, project string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	if !checkComposeConfirm(w, rid, project, composeQueryConfirm(r)) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeUp, Project: project, Confirm: project,
	})
}

// handleComposeDown answers POST /v1/compose/{project}/down?confirm=. It stops
// the project's running members and leaves containers, networks, volumes and the
// stored file in place. The gate checks confirm before it spends the token; this
// second check protects a server whose gate is disabled, and it is the one a
// test can observe without a key.
func (s *APIServer) handleComposeDown(w http.ResponseWriter, r *http.Request, rid, project string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	if !checkComposeConfirm(w, rid, project, composeQueryConfirm(r)) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeDown, Project: project, Confirm: project,
	})
}

// requireComposeDownConfirm is §4.7 for the member stop. The project travels in
// the path and repeats in ?confirm=, so it shares the one path/query check with
// the project removal.
func requireComposeDownConfirm(w http.ResponseWriter, r *http.Request, _ []byte, rid string) bool {
	return requireComposePathConfirm(w, r, rid)
}

// composeQueryConfirm is the typed confirmation of every compose target whose
// project has to be typed; the panel sends the value the operator typed, not a
// name reconstructed here.
func composeQueryConfirm(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("confirm"))
}

// checkComposeConfirm is the one comparison both the gate and the handlers use.
func checkComposeConfirm(w http.ResponseWriter, rid, project, confirm string) bool {
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"a compose action must repeat the project in the query's confirm")
	case confirm != project:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the compose project of this call")
	default:
		return true
	}
}

// writeComposeResult normalises one request, dispatches it through the shared
// backend, audits a mutation and writes the envelope.
func (s *APIServer) writeComposeResult(w http.ResponseWriter, r *http.Request, rid string,
	req protocol.DockerManageRequest) {
	extendDockerWriteDeadline(w, req.Action)
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	// A save that pulls does compose.pull's work before its up, so it gets
	// compose.pull's budget and the matching socket write deadline; a save
	// without pull keeps the two-minute one.
	budgetAction := req.Action
	if req.Action == protocol.DockerActionComposeSave && req.Pull {
		budgetAction = protocol.DockerActionComposePull
		extendWriteDeadline(w, dockerctl.Timeout(budgetAction)+writeDeadlineMargin)
	}
	ctx, cancel := dockerActionContext(r.Context(), budgetAction)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitComposeAudit(r, req)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// emitComposeAudit records the compose mutations; a read emits nothing.
func (s *APIServer) emitComposeAudit(r *http.Request, req protocol.DockerManageRequest) {
	switch req.Action {
	case protocol.DockerActionComposeSave:
		s.emitActionAudit(r, "docker.compose.save", apiToolDockerCompose, req.Project, nil)
	case protocol.DockerActionComposeApply:
		s.emitActionAudit(r, "docker.compose.apply", apiToolDockerCompose, req.Project, nil)
	case protocol.DockerActionComposeUp:
		s.emitActionAudit(r, "docker.compose.up", apiToolDockerCompose, req.Project, nil)
	case protocol.DockerActionComposeDown:
		s.emitActionAudit(r, "docker.compose.down", apiToolDockerComposeDown, req.Project, nil)
	case protocol.DockerActionComposeRemove:
		s.emitActionAudit(r, "docker.compose.remove", apiToolDockerComposeRemove, req.Project, nil)
	case protocol.DockerActionComposePull:
		s.emitActionAudit(r, "docker.compose.pull", apiToolDockerCompose, req.Project, nil)
	case protocol.DockerActionComposeRebuild:
		s.emitActionAudit(r, "docker.compose.rebuild", apiToolDockerComposeRebuild, req.Project, nil)
	case protocol.DockerActionComposeRestart:
		s.emitActionAudit(r, "docker.compose.restart", apiToolDockerCompose, req.Project, nil)
	case protocol.DockerActionComposeBackup:
		s.emitActionAudit(r, "docker.compose.backup", apiToolDockerCompose, req.Project, nil)
	}
}
