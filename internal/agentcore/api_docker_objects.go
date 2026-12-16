package agentcore

// P4a-7d: the network and volume write half of the local Docker surface
// (docs/design/agent-api.md §9.9).
//
// Served here: POST /v1/networks, DELETE /v1/networks/{id}, POST /v1/volumes and
// DELETE /v1/volumes/{name}. The two GET collections stay in
// api_docker_images.go because they are reads; routeDocker hands every
// network/volume path to this file before the image dispatcher sees it.
// Execution stays in the fixed docker.manage backend (docker_tool.go); this
// file only validates the protocol shape, routes writes through runWrite and
// maps dockerctl codes. It never calls the Engine directly and never grows
// dockerctl, and names are one path segment each.
//
// network create is docker.network (write); network remove is
// docker.network.delete (destructive) and repeats the target in ?confirm=.
// volume create is docker.volume (write); volume remove is
// docker.volume.delete (destructive) and repeats the volume name in ?confirm=.
// A network may be addressed by id or name, so the HTTP gate only requires a
// non-empty confirmation; dockerctl resolves the network and compares the
// confirmation against its name. A volume is addressed by name, so the gate can
// compare it to the path before the approval token is spent.

import (
	"net/http"
	"net/url"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// init registers the four storage write methods with runWrite's table.
func init() {
	writeToolMethod[apiToolDockerNetwork] = http.MethodPost
	writeToolMethod[apiToolDockerNetworkDelete] = http.MethodDelete
	writeToolMethod[apiToolDockerVolume] = http.MethodPost
	writeToolMethod[apiToolDockerVolumeDelete] = http.MethodDelete
}

// routeDockerStorage dispatches /v1/networks and /v1/volumes. Every path under
// those prefixes is claimed, so a deeper or malformed one cannot fall through
// to another surface's 404.
func (s *APIServer) routeDockerStorage(w http.ResponseWriter, r *http.Request, rid string) {
	p := r.URL.Path
	switch {
	case p == apiPathNetworksPrune:
		s.routeDockerStoragePrune(w, r, rid, apiToolDockerNetworkPrune,
			protocol.DockerActionPruneNetworks)
	case p == apiPathVolumesPrune:
		s.routeDockerStoragePrune(w, r, rid, apiToolDockerVolumePrune,
			protocol.DockerActionPruneVolumes)
	case p == apiPathNetworks:
		s.routeDockerStorageCollection(w, r, rid, networksAPI)
	case strings.HasPrefix(p, apiPathNetworks+"/"):
		s.routeDockerStorageItem(w, r, rid, networksAPI)
	case p == apiPathVolumes:
		s.routeDockerStorageCollection(w, r, rid, volumesAPI)
	case strings.HasPrefix(p, apiPathVolumes+"/"):
		s.routeDockerStorageItem(w, r, rid, volumesAPI)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// dockerStorageAPI names the one collection a handler serves, so network and
// volume routing share one switch instead of duplicating it.
type dockerStorageAPI struct {
	path, createTool, removeTool string
	create                       dockerStorageWrite
	remove                       dockerStorageRemove
}

// dockerStorageWrite and dockerStorageRemove bind one method of APIServer in
// the route table; the receiver is passed at call time.
type dockerStorageWrite func(*APIServer, http.ResponseWriter, *http.Request, string)
type dockerStorageRemove func(*APIServer, http.ResponseWriter, *http.Request, string, string)

var networksAPI = dockerStorageAPI{
	path: apiPathNetworks, createTool: apiToolDockerNetwork,
	removeTool: apiToolDockerNetworkDelete,
	create:     (*APIServer).handleDockerNetworkCreate,
	remove:     (*APIServer).handleDockerNetworkRemove,
}

var volumesAPI = dockerStorageAPI{
	path: apiPathVolumes, createTool: apiToolDockerVolume,
	removeTool: apiToolDockerVolumeDelete,
	create:     (*APIServer).handleDockerVolumeCreate,
	remove:     (*APIServer).handleDockerVolumeRemove,
}

// routeDockerStorageCollection owns GET/HEAD (the list) and POST (create). A
// node without a manager answers 503 before the approval gate, like every other
// Docker write.
func (s *APIServer) routeDockerStorageCollection(w http.ResponseWriter, r *http.Request,
	rid string, api dockerStorageAPI) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDockerStorageList(w, r, rid, api)
	case http.MethodPost:
		if _, ok := s.dockerBackend(w, rid); !ok {
			return
		}
		s.runWrite(w, r, api.createTool, rid, func(w http.ResponseWriter, r *http.Request, rid string) {
			api.create(s, w, r, rid)
		})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// handleDockerStorageList keeps the read path in api_docker_images.go the one
// owner of its query parameter.
func (s *APIServer) handleDockerStorageList(w http.ResponseWriter, r *http.Request,
	rid string, api dockerStorageAPI) {
	if api.path == apiPathNetworks {
		s.handleDockerNetworks(w, r, rid)
		return
	}
	s.handleDockerVolumes(w, r, rid)
}

// routeDockerStorageItem owns DELETE /v1/{networks|volumes}/{name}. The target
// is exactly one segment; a trailing slash or a deeper path is no route.
func (s *APIServer) routeDockerStorageItem(w http.ResponseWriter, r *http.Request,
	rid string, api dockerStorageAPI) {
	target, ok := dockerStorageNameFromPath(r, api.path)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	if r.Method != http.MethodDelete {
		writeMethodNotAllowed(w, rid, http.MethodDelete)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, api.removeTool, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			api.remove(s, w, r, rid, target)
		})
}

// handleDockerNetworkCreate answers POST /v1/networks {"name","driver"}.
func (s *APIServer) handleDockerNetworkCreate(w http.ResponseWriter, r *http.Request, rid string) {
	var body struct {
		Name   string `json:"name,omitempty"`
		Driver string `json:"driver,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionNetworkCreate, Name: body.Name, Driver: body.Driver,
	})
}

// handleDockerVolumeCreate answers POST /v1/volumes {"name","driver"}.
// dockerctl creates local volumes only; "local" (or absent) is accepted and any
// other driver is refused here instead of being silently ignored.
func (s *APIServer) handleDockerVolumeCreate(w http.ResponseWriter, r *http.Request, rid string) {
	var body struct {
		Name   string `json:"name,omitempty"`
		Driver string `json:"driver,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	if driver := strings.TrimSpace(body.Driver); driver != "" && driver != "local" {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerUnsupported,
			"存储卷只支持 local 驱动"))
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionVolumeCreate, Name: body.Name,
	})
}

// handleDockerNetworkRemove answers DELETE /v1/networks/{id}?confirm=. The
// backend resolves the id or name and compares the confirmation to the name.
func (s *APIServer) handleDockerNetworkRemove(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionNetworkRemove, ID: id,
		Confirm: r.URL.Query().Get("confirm"),
	})
}

// handleDockerVolumeRemove answers DELETE /v1/volumes/{name}?confirm=&force=.
func (s *APIServer) handleDockerVolumeRemove(w http.ResponseWriter, r *http.Request,
	rid, name string) {
	q := r.URL.Query()
	force, ok := dockerBoolArg(w, rid, q.Get("force"))
	if !ok {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionVolumeRemove, ID: name,
		Confirm: q.Get("confirm"), Force: force,
	})
}

// emitDockerStorageAudit records the four storage mutations.
func (s *APIServer) emitDockerStorageAudit(r *http.Request, req protocol.DockerManageRequest) {
	tool, event, target := apiToolDockerNetwork, "docker.network.create", req.Name
	switch req.Action {
	case protocol.DockerActionNetworkRemove:
		tool, event, target = apiToolDockerNetworkDelete, "docker.network.remove", req.ID
	case protocol.DockerActionVolumeCreate:
		tool, event, target = apiToolDockerVolume, "docker.volume.create", req.Name
	case protocol.DockerActionVolumeRemove:
		tool, event, target = apiToolDockerVolumeDelete, "docker.volume.remove", req.ID
	}
	s.emitActionAudit(r, event, tool, target, nil)
}

// requireDockerStorageConfirm is the §4.7 confirmation of the two storage
// removals. A volume repeats its path name exactly. A network may be addressed
// by id or name, so the gate can only require the typed name; dockerctl
// resolves the network and rejects a confirmation that does not match its name.
func requireDockerStorageConfirm(w http.ResponseWriter, r *http.Request, tool, rid string) bool {
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	if confirm == "" {
		return writeConfirmError(w, rid, "confirm_required",
			"removing this Docker object must repeat its name in the query's confirm")
	}
	if tool != apiToolDockerVolumeDelete {
		return true
	}
	target, ok := dockerStorageNameFromPath(r, apiPathVolumes)
	if !ok || confirm != target {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the volume this call removes")
	}
	return true
}

// dockerStorageNameFromPath reads the one name after the collection prefix.
// The path is unescaped once, and a decoded slash, a backslash, a query byte or
// a dot segment is refused before it can name another route or a parent.
func dockerStorageNameFromPath(r *http.Request, prefix string) (string, bool) {
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, prefix+"/") {
		return "", false
	}
	segment := strings.TrimPrefix(escaped, prefix+"/")
	if segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	name, err := url.PathUnescape(segment)
	if err != nil || name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\?#") {
		return "", false
	}
	return name, true
}
