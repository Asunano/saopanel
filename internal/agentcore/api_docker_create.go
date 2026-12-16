package agentcore

// P4a: POST /v1/containers creates and starts one admin-defined container
// (docs/design/agent-api.md §9.9). The write is docker.container (write), the
// same tool the four lifecycle POSTs use, so the panel mints one approval for
// the whole container write surface and the route table stays small.
//
// The body is protocol.DockerCreateSpec itself, not a DockerManageRequest: the
// internal envelope is an implementation detail, while the create vocabulary is
// a wire contract (image/name/ports/env/binds/restart/cmd). Nothing else is
// expressible, so a request that names privileged mode, host networking or a
// HostConfig field fails decodeStrict instead of being silently dropped.
// Execution stays in the fixed docker.manage backend (docker_tool.go); this
// file only shapes, gates and answers — it never grows dockerctl.
//
// The answer is 201 with DockerCreateResult because the call created a resource
// and started it; the panel needs the resolved id and name to refresh its list.

import (
	"bytes"
	"io"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// dockerCreateBodyMaxBytes is the §2.6 small-write bound, not the 64 KiB rename
// bound: one spec may carry 32 port bindings plus 64 environment entries of up
// to 4 KiB each, so a valid create body can exceed the smaller JSON endpoints.
// It also matches apiApprovalBodyLimit, which buffers exactly these bytes.
const dockerCreateBodyMaxBytes = 4 << 20

// routeContainersCollection owns GET/HEAD (the list read) and POST (create) on
// /v1/containers. A node without a manager answers 503 before the approval
// gate, like every other Docker write.
func (s *APIServer) routeContainersCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDockerContainers(w, r, rid)
	case http.MethodPost:
		if _, ok := s.dockerBackend(w, rid); !ok {
			return
		}
		s.runWrite(w, r, apiToolDockerContainer, rid, s.handleDockerContainerCreate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// handleDockerContainerCreate answers POST /v1/containers with 201. The spec is
// validated by NormalizeManageRequest before the daemon is touched, so a bad
// image, port or bind stays a 422 and never reaches dockerctl.
func (s *APIServer) handleDockerContainerCreate(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	var spec protocol.DockerCreateSpec
	if !decodeDockerJSONLimit(w, r, rid, &spec, dockerCreateBodyMaxBytes) {
		return
	}
	req := protocol.DockerManageRequest{Action: protocol.DockerActionCreate, Spec: &spec}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	// Create has its own 60s daemon budget, so the 30s server write deadline
	// must be raised here exactly as writeDockerResult raises it for the other
	// long actions.
	extendDockerWriteDeadline(w, req.Action)
	ctx, cancel := dockerActionContext(r.Context(), req.Action)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.container.create", apiToolDockerContainer, spec.Name, nil)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// readDockerBody reads one bounded body. A missing body is an empty body, which
// every Docker JSON endpoint accepts as "keep the defaults".
func readDockerBody(w http.ResponseWriter, r *http.Request, rid string, limit int64) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"cannot read request body"))
		return nil, false
	}
	if int64(len(raw)) > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return nil, false
	}
	return raw, true
}

// decodeDockerJSONLimit decodes an optional JSON body under an explicit bound.
// An absent or blank body is valid; unknown fields and trailing values are
// rejected.
func decodeDockerJSONLimit(w http.ResponseWriter, r *http.Request, rid string, v any, limit int64) bool {
	raw, ok := readDockerBody(w, r, rid, limit)
	if !ok {
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := decodeStrict(raw, v); err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"request body is not valid JSON"))
		return false
	}
	return true
}
