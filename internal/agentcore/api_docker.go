package agentcore

// P4a-7: the container HTTP surface of the local Docker manager
// (docs/design/agent-api.md §9.9).
//
// Served here: GET /v1/docker/status, GET /v1/containers, GET
// /v1/containers/{id}, GET /v1/containers/{id}/logs, GET
// /v1/containers/{id}/stats, POST /v1/containers/{id}/{start|stop|restart},
// POST /v1/containers/{id}/rename and DELETE /v1/containers/{id}. POST on the
// collection itself is the create (api_docker_create.go). The image routes are
// dispatched by api_docker_images.go, the network/volume writes by
// api_docker_objects.go and the /v1/compose routes by api_docker_compose.go.
// Execution stays in the fixed docker.manage backend (docker_tool.go); this
// file only validates the protocol shape, routes writes through runWrite and
// maps dockerctl codes. It never calls the Engine directly and never grows
// dockerctl.
//
// start/stop/restart/rename and the create share docker.container (write);
// removing a container is docker.container.remove (destructive) and repeats the
// path's container in ?confirm=. The BFF (nodes_docker.go) mints those
// approvals; this file only publishes the tool ids and risk classes.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathDockerStatus = "/v1/docker/status"
	apiPathContainers   = "/v1/containers"

	// dockerJSONBodyMaxBytes bounds the rename body; it is far below the 1 MiB
	// request bound, so an oversized body fails here, not in a backend.
	dockerJSONBodyMaxBytes = 64 << 10
)

// init registers the two write methods with runWrite's table.
func init() {
	writeToolMethod[apiToolDockerContainer] = http.MethodPost
	writeToolMethod[apiToolDockerContainerRemove] = http.MethodDelete
}

// routeDocker dispatches /v1/docker, /v1/containers, /v1/images, /v1/networks,
// /v1/volumes and /v1/compose. Every path under those prefixes is claimed, so a
// deeper or malformed one cannot fall through to another surface's 404.
func (s *APIServer) routeDocker(w http.ResponseWriter, r *http.Request, rid string) bool {
	p := r.URL.Path
	switch {
	case p == apiPathDockerHost || p == apiPathDockerHostInstall ||
		p == apiPathDockerHostMirror || p == apiPathDockerHostUninstall ||
		p == apiPathDockerHostService:
		s.routeDockerHostSurface(w, r, rid)
	case p == apiPathDockerStatsBatch:
		s.handleDockerStatsBatch(w, r, rid)
	case p == apiPathDockerStatus:
		if requireGET(w, r, rid) {
			s.handleDockerStatus(w, r, rid)
		}
	case p == apiPathContainersPrune:
		s.routeDockerContainerPrune(w, r, rid)
	case p == apiPathContainers:
		s.routeContainersCollection(w, r, rid)
	case strings.HasPrefix(p, apiPathContainers+"/"):
		s.routeContainerPath(w, r, rid)
	case p == apiPathImages || strings.HasPrefix(p, apiPathImages+"/"):
		s.routeDockerObjects(w, r, rid)
	case p == apiPathNetworks || strings.HasPrefix(p, apiPathNetworks+"/") ||
		p == apiPathVolumes || strings.HasPrefix(p, apiPathVolumes+"/"):
		s.routeDockerStorage(w, r, rid)
	case p == apiPathBuildCachePrune:
		s.routeDockerBuildPrune(w, r, rid)
	case p == "/v1/build-cache" || strings.HasPrefix(p, "/v1/build-cache/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	case p == apiPathCompose || strings.HasPrefix(p, apiPathCompose+"/"):
		s.routeCompose(w, r, rid)
	case p == apiPathDockerBackups || strings.HasPrefix(p, apiPathDockerBackups+"/"):
		s.routeDockerBackups(w, r, rid)
	case p == "/v1/docker" || strings.HasPrefix(p, "/v1/docker/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	default:
		return false
	}
	return true
}

// routeContainerPath splits /v1/containers/{id} from
// /v1/containers/{id}/{action}. A trailing slash, an empty segment or a deeper
// path is still claimed and answered 404.
func (s *APIServer) routeContainerPath(w http.ResponseWriter, r *http.Request, rid string) {
	segs := strings.Split(strings.TrimPrefix(r.URL.Path, apiPathContainers+"/"), "/")
	switch {
	case len(segs) == 1 && segs[0] != "":
		s.routeContainerItem(w, r, rid, segs[0])
	case len(segs) == 2 && segs[0] != "" && segs[1] != "":
		s.routeContainerAction(w, r, rid, segs[0], segs[1])
	case len(segs) == 3 && segs[0] != "" && segs[1] == "logs" && segs[2] == "stream":
		s.handleDockerLogsStream(w, r, rid, segs[0])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeContainerItem owns GET /v1/containers/{id} (inspect) and DELETE (remove).
// The backend gate runs before runWrite, so a node without a manager answers
// 503 instead of an approval failure.
func (s *APIServer) routeContainerItem(w http.ResponseWriter, r *http.Request, rid, id string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.writeDockerResult(w, r, rid,
			protocol.DockerManageRequest{Action: protocol.DockerActionInspect, ID: id})
	case http.MethodDelete:
		if _, ok := s.dockerBackend(w, rid); !ok {
			return
		}
		s.runWrite(w, r, apiToolDockerContainerRemove, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDockerRemove(w, r, rid, id)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

// routeContainerAction owns /v1/containers/{id}/{action}. An unknown action
// word is 404: the endpoint does not exist, so it is not a protocol 422.
func (s *APIServer) routeContainerAction(w http.ResponseWriter, r *http.Request,
	rid, id, action string) {
	switch action {
	case "logs":
		if requireGET(w, r, rid) {
			s.handleDockerLogs(w, r, rid, id)
		}
	case "stats":
		if requireGET(w, r, rid) {
			s.handleDockerStats(w, r, rid, id)
		}
	case "start", "stop", "restart", "rename":
		s.routeContainerWrite(w, r, rid, id, action)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeContainerWrite runs one POST action through runWrite. dockerctl
// re-validates the action word inside the handler.
func (s *APIServer) routeContainerWrite(w http.ResponseWriter, r *http.Request,
	rid, id, action string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerContainer, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDockerContainerAction(w, r, rid, id, action)
		})
}

// handleDockerStatus answers GET /v1/docker/status.
func (s *APIServer) handleDockerStatus(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeDockerResult(w, r, rid,
		protocol.DockerManageRequest{Action: protocol.DockerActionStatus})
}

// handleDockerContainers answers GET /v1/containers?all=&query=&state=&limit=&offset=.
// The backend filters, bounds and paginates; an invalid value is 422 first.
func (s *APIServer) handleDockerContainers(w http.ResponseWriter, r *http.Request, rid string) {
	q := r.URL.Query()
	all, ok := dockerBoolArg(w, rid, q.Get("all"))
	if !ok {
		return
	}
	limit, ok := dockerIntArg(w, rid, q.Get("limit"))
	if !ok {
		return
	}
	offset, ok := dockerIntArg(w, rid, q.Get("offset"))
	if !ok {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionPS, All: all, Query: q.Get("query"),
		State: q.Get("state"), Limit: limit, Offset: offset,
	})
}

// handleDockerLogs answers GET /v1/containers/{id}/logs?tail=. An absent tail
// keeps the protocol default and an invalid one is 422.
func (s *APIServer) handleDockerLogs(w http.ResponseWriter, r *http.Request, rid, id string) {
	q := r.URL.Query()
	tail, err := dockerctl.NormalizeTail(q.Get("tail"))
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	timestamps, ok := dockerBoolArg(w, rid, q.Get("timestamps"))
	if !ok {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionLogs, ID: id, Tail: tail, Timestamps: timestamps,
	})
}

// handleDockerContainerAction answers the four POST routes. A lifecycle call
// accepts only an empty body; rename reads the protocol's name field.
func (s *APIServer) handleDockerContainerAction(w http.ResponseWriter, r *http.Request,
	rid, id, action string) {
	var body struct {
		Name string `json:"name,omitempty"`
	}
	if action == "rename" {
		if !decodeDockerJSON(w, r, rid, &body) {
			return
		}
	} else if !decodeDockerJSON(w, r, rid, &struct{}{}) {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: action, ID: id, Name: body.Name,
	})
}

// handleDockerRemove answers DELETE /v1/containers/{id}?confirm=&force=&remove_volumes=.
// The confirm check that protects the approval token runs in the gate; the
// backend resolves the container name and compares it again. remove_volumes
// becomes the Engine's ?v=1: anonymous volumes go with the container, named
// volumes always survive.
func (s *APIServer) handleDockerRemove(w http.ResponseWriter, r *http.Request, rid, id string) {
	q := r.URL.Query()
	force, ok := dockerBoolArg(w, rid, q.Get("force"))
	if !ok {
		return
	}
	removeVolumes, ok := dockerBoolArg(w, rid, q.Get("remove_volumes"))
	if !ok {
		return
	}
	confirm := q.Get("confirm")
	if strings.TrimSpace(confirm) == id {
		mgr, ok := s.dockerBackend(w, rid)
		if !ok {
			return
		}
		if name, err := dockerContainerName(r.Context(), mgr, id); err == nil && name != "" {
			confirm = name
		}
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionRemove, ID: id,
		Confirm: confirm, Force: force, RemoveVolumes: removeVolumes,
	})
}

// writeDockerResult normalises one request, dispatches it through the shared
// backend and writes the envelope. Validation failures never reach the daemon.
func (s *APIServer) writeDockerResult(w http.ResponseWriter, r *http.Request, rid string,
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
	ctx, cancel := dockerActionContext(r.Context(), req.Action)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	switch req.Action {
	case protocol.DockerActionStart, protocol.DockerActionStop,
		protocol.DockerActionRestart, protocol.DockerActionRename:
		s.emitActionAudit(r, "docker.container."+req.Action, apiToolDockerContainer, req.ID, nil)
	case protocol.DockerActionRemove:
		s.emitActionAudit(r, "docker.container.remove", apiToolDockerContainerRemove, req.ID, nil)
	case protocol.DockerActionImageRemove, protocol.DockerActionPrune, protocol.DockerActionPull:
		s.emitDockerImageAudit(r, req)
	case protocol.DockerActionPruneContainers, protocol.DockerActionPruneVolumes,
		protocol.DockerActionPruneNetworks, protocol.DockerActionPruneBuildCache:
		s.emitDockerPruneAudit(r, req, data)
	case protocol.DockerActionNetworkCreate, protocol.DockerActionNetworkRemove,
		protocol.DockerActionVolumeCreate, protocol.DockerActionVolumeRemove:
		s.emitDockerStorageAudit(r, req)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// dockerBackend is the fail-closed gate for a missing manager.
func (s *APIServer) dockerBackend(w http.ResponseWriter, rid string) (dockerManager, bool) {
	if s.docker == nil {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"Docker 管理器未初始化", rid)
		return nil, false
	}
	return s.docker, true
}

// dockerBoolArg parses the optional boolean queries. An empty value means
// false; an unrecognised one is a 422, never a silent default.
func dockerBoolArg(w http.ResponseWriter, rid, raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "off", "no":
		return false, true
	case "1", "true", "on", "yes":
		return true, true
	default:
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"布尔查询参数必须是 1/0 或 true/false"))
		return false, false
	}
}

// dockerIntArg parses one optional integer query. An empty value keeps the
// protocol default; dockerctl bounds the value.
func dockerIntArg(w http.ResponseWriter, rid, raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"limit/offset 必须是整数"))
		return 0, false
	}
	return n, true
}

// decodeDockerJSON reads an optional JSON body under the small-JSON bound. The
// bounded reader lives with the create route, which raises it to 4 MiB.
func decodeDockerJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	return decodeDockerJSONLimit(w, r, rid, v, dockerJSONBodyMaxBytes)
}

// writeDockerError maps a backend failure onto the §5.4 envelope. An uncoded
// deadline is docker_timeout and anything else is docker_error, so a client
// always sees a stable docker_* code.
func writeDockerError(w http.ResponseWriter, rid string, err error) {
	code := dockerctl.CodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeDockerTimeout
		} else {
			code = protocol.CodeDockerError
		}
	}
	writeAPIError(w, dockerHTTPStatus(code), code, err.Error(), rid)
}

// dockerHTTPStatus is this surface's stable code -> HTTP map: malformed input is
// 422, a missing resource 404, a state conflict 409, an unavailable daemon or
// permission 503, a timeout 504 and an execution failure 502.
func dockerHTTPStatus(code string) int {
	switch code {
	case protocol.CodeDockerRequestInvalid, protocol.CodeDockerContainerInvalid,
		protocol.CodeDockerImageInvalid, protocol.CodeDockerComposeInvalid,
		protocol.CodeDockerBackupInvalid, protocol.CodeDockerBackupEncrypted,
		protocol.CodeDockerConfirmInvalid,
		protocol.CodeDockerUnsupported:
		return http.StatusUnprocessableEntity
	case protocol.CodeDockerContainerNotFound, protocol.CodeDockerImageNotFound,
		protocol.CodeDockerComposeNotFound, protocol.CodeDockerBackupNotFound,
		protocol.CodeDockerNetworkNotFound:
		return http.StatusNotFound
	case protocol.CodeDockerConflict, protocol.CodeDockerBackupConflict:
		return http.StatusConflict
	case protocol.CodeDockerDisabled, protocol.CodeDockerUnavailable,
		protocol.CodeDockerAdminRequired, protocol.CodeDockerNotAllowed,
		protocol.CodeDockerRootRequired, protocol.CodeDockerNodeOffline:
		return http.StatusServiceUnavailable
	case protocol.CodeDockerTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}
