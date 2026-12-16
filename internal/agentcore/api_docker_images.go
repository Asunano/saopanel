package agentcore

// P4a-7b: the image, network and volume half of the local Docker surface
// (docs/design/agent-api.md §9.9).
//
// Served here: GET /v1/images, DELETE /v1/images/{ref}, POST /v1/images/pull,
// POST /v1/images/tag, POST /v1/images/prune, GET /v1/networks and
// GET /v1/volumes. Execution stays in the fixed docker.manage backend
// (docker_tool.go); this file only validates the protocol shape, routes writes
// through runWrite and maps dockerctl codes. It never calls the Engine directly
// and never grows dockerctl. The asynchronous pull triple
// (POST /v1/images/pull/start, GET /v1/images/pull/status and
// POST /v1/images/pull/cancel) lives in api_docker_pull.go.
//
// pull is synchronous on this route: POST /v1/images/pull waits for the
// daemon's progress stream and answers the final DockerPullResult. The HTTP
// server bounds one request at 30s (apiRequestTimeout), so a sync pull of a
// large image can answer docker_timeout; the page should use the async triple
// for a multi-minute pull. A timeout is "retry", not "the image does not
// exist".
//
// Removing an image is docker.image.remove (destructive) and repeats the path's
// reference in ?confirm=. Prune is docker.image.prune (destructive) and its
// confirm is the fixed literal "prune" (dockerctl re-checks the canonical
// "PRUNE"). Pull is docker.image.pull (write); tagging is docker.image (write)
// and only adds a local reference to an image that is already present.

import (
	"net/http"
	"net/url"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathImages   = "/v1/images"
	apiPathNetworks = "/v1/networks"
	apiPathVolumes  = "/v1/volumes"

	// apiToolDockerImage is the approval id of POST /v1/images/tag. Tagging
	// only adds a local reference to an existing image, so it is a write; the
	// rest of this surface's ids live in api_approval_tools.go.
	apiToolDockerImage = "docker.image"

	// dockerImagePruneConfirm is the canonical literal dockerctl.Prune compares
	// against. The HTTP surface accepts "prune" in either case and always hands
	// the backend this value.
	dockerImagePruneConfirm = "PRUNE"
)

// init registers the four image write methods with runWrite's table.
func init() {
	writeToolMethod[apiToolDockerImage] = http.MethodPost
	writeToolMethod[apiToolDockerImagePull] = http.MethodPost
	writeToolMethod[apiToolDockerImagePullCancel] = http.MethodPost
	writeToolMethod[apiToolDockerImageRemove] = http.MethodDelete
	writeToolMethod[apiToolDockerImagePrune] = http.MethodPost
	writeToolMethod[apiToolDockerImagePush] = http.MethodPost
	writeToolMethod[apiToolDockerImagePushCancel] = http.MethodPost
}

// routeDockerObjects dispatches /v1/images, /v1/networks and /v1/volumes. Every
// path under those prefixes is claimed, so a deeper or malformed one cannot
// fall through to another surface's 404.
func (s *APIServer) routeDockerObjects(w http.ResponseWriter, r *http.Request, rid string) {
	p := r.URL.Path
	switch {
	case p == apiPathImages || strings.HasPrefix(p, apiPathImages+"/"):
		s.routeImages(w, r, rid)
	case p == apiPathNetworks:
		if requireGET(w, r, rid) {
			s.handleDockerNetworks(w, r, rid)
		}
	case p == apiPathVolumes:
		if requireGET(w, r, rid) {
			s.handleDockerVolumes(w, r, rid)
		}
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeImages splits GET /v1/images from the save/pull/push/tag/prune actions,
// the export download namespace and the DELETE /v1/images/{ref} item. A reference
// may contain slashes, so everything after the prefix is one image reference,
// not a path hierarchy; the fixed action namespaces are claimed first.
func (s *APIServer) routeImages(w http.ResponseWriter, r *http.Request, rid string) {
	switch p := r.URL.Path; {
	case p == apiPathImages:
		if requireGET(w, r, rid) {
			s.handleDockerImages(w, r, rid)
		}
	case p == apiPathImagesSave:
		s.routeImageSave(w, r, rid)
	case p == apiPathImagesPullStart:
		// POST starts one pull and answers 202 with its first progress
		// snapshot; the pull itself runs in the manager's background runner.
		s.routeDockerPullStart(w, r, rid)
	case p == apiPathImagesPullStatus:
		// Status is a read: no approval token, same as GET /v1/images.
		if requireGET(w, r, rid) {
			s.handleDockerPullStatus(w, r, rid)
		}
	case p == apiPathImagesPullCancel:
		s.routeDockerPullCancel(w, r, rid)
	case p == apiPathImagesPull:
		s.routeImageWrite(w, r, rid, apiToolDockerImagePull, s.handleDockerImagePull)
	case p == apiPathImagesPush:
		// POST starts one registry push and answers 202 with its first progress
		// snapshot; the push itself runs in the manager's background runner.
		s.routeDockerPushStart(w, r, rid)
	case p == apiPathImagesPushStatus:
		// Status is a read: no approval token, same as GET /v1/images.
		if requireGET(w, r, rid) {
			s.handleDockerPushStatus(w, r, rid)
		}
	case p == apiPathImagesPushCancel:
		s.routeDockerPushCancel(w, r, rid)
	case p == apiPathImages+"/tag":
		s.routeImageWrite(w, r, rid, apiToolDockerImage, s.handleDockerImageTag)
	case p == apiPathImages+"/prune":
		s.routeImageWrite(w, r, rid, apiToolDockerImagePrune, s.handleDockerImagePrune)
	case p == apiPathImagesExports || strings.HasPrefix(p, apiPathImagesExports+"/"):
		s.routeImageExports(w, r, rid)
	case p == apiPathImagesUploads || strings.HasPrefix(p, apiPathImagesUploads+"/"):
		// The chunked image transfer owns this namespace; it must be claimed
		// before the item route, which would read "uploads" as a reference.
		if !s.routeImageUploads(w, r, rid) {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		}
	case strings.HasPrefix(p, apiPathImages+"/"):
		s.routeImageItem(w, r, rid)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeImageWrite runs one POST image action through runWrite. The backend gate
// runs first, so a node without a manager answers 503 instead of an approval
// failure.
func (s *APIServer) routeImageWrite(w http.ResponseWriter, r *http.Request,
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

// routeImageItem owns DELETE /v1/images/{ref}. The reference is unescaped from
// the raw path, so a registry-qualified name sent as one segment (nginx%2Fapp)
// and one sent literally (nginx/app) both reach the backend unchanged.
func (s *APIServer) routeImageItem(w http.ResponseWriter, r *http.Request, rid string) {
	ref, ok := dockerImageRefFromPath(r)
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
	s.runWrite(w, r, apiToolDockerImageRemove, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDockerImageRemove(w, r, rid, ref)
		})
}

// handleDockerImagePull answers POST /v1/images/pull with a JSON body
// {"reference":"..."}. It is the synchronous action: the request waits for the
// pull and returns DockerPullResult (see the file header on the 30s bound).
func (s *APIServer) handleDockerImagePull(w http.ResponseWriter, r *http.Request, rid string) {
	var body struct {
		Reference string `json:"reference,omitempty"`
		Username  string `json:"username,omitempty"`
		Password  string `json:"password,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionPull, Reference: body.Reference,
		Username: body.Username, Password: body.Password,
	})
}

// handleDockerImageTag answers POST /v1/images/tag with a JSON body
// {"source":"...","target":"..."}. The target is a new reference, so both are
// validated by NormalizeManageRequest before the daemon is touched; a bad
// source or target stays a 422. The action is audited here rather than in the
// read/write dispatcher because this route is the only tag entry.
func (s *APIServer) handleDockerImageTag(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	var body struct {
		Source string `json:"source,omitempty"`
		Target string `json:"target,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	req := protocol.DockerManageRequest{
		Action: protocol.DockerActionImageTag, ID: body.Source, Reference: body.Target,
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
	s.emitActionAudit(r, "docker.image.tag", apiToolDockerImage, req.Reference, nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// handleDockerImagePrune answers POST /v1/images/prune?confirm=prune. Only
// dangling images are pruned: dockerctl.Prune has no "all" switch, so all=1 is
// refused rather than silently pruning less than the caller asked for.
func (s *APIServer) handleDockerImagePrune(w http.ResponseWriter, r *http.Request, rid string) {
	q := r.URL.Query()
	all, ok := dockerBoolArg(w, rid, q.Get("all"))
	if !ok {
		return
	}
	if all {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerUnsupported,
			"镜像清理只处理悬空镜像，本后端不支持 all=1"))
		return
	}
	confirm := strings.TrimSpace(q.Get("confirm"))
	if strings.EqualFold(confirm, "prune") {
		confirm = dockerImagePruneConfirm
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionPrune, Confirm: confirm,
	})
}

// handleDockerImageRemove answers DELETE /v1/images/{ref}?confirm=&force=.
// The confirm check that protects the approval token runs in the gate; the
// backend resolves the reference and compares it again.
func (s *APIServer) handleDockerImageRemove(w http.ResponseWriter, r *http.Request, rid, ref string) {
	q := r.URL.Query()
	force, ok := dockerBoolArg(w, rid, q.Get("force"))
	if !ok {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageRemove, Reference: ref,
		Confirm: q.Get("confirm"), Force: force,
	})
}

// emitDockerImageAudit records the three image mutations. Pull is included
// because it changes local state even though it removes nothing.
func (s *APIServer) emitDockerImageAudit(r *http.Request, req protocol.DockerManageRequest) {
	tool, event := apiToolDockerImagePull, "docker.image.pull"
	switch req.Action {
	case protocol.DockerActionImageRemove:
		tool, event = apiToolDockerImageRemove, "docker.image.remove"
	case protocol.DockerActionPrune:
		tool, event = apiToolDockerImagePrune, "docker.image.prune"
	}
	s.emitActionAudit(r, event, tool, req.Reference, nil)
}

// dockerImageRefFromPath reads the one reference after /v1/images/. An empty
// segment, a slashless trailing slash or an unescapeable path is not a route.
func dockerImageRefFromPath(r *http.Request) (string, bool) {
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, apiPathImages+"/") {
		return "", false
	}
	segment := strings.TrimPrefix(escaped, apiPathImages+"/")
	if segment == "" {
		return "", false
	}
	ref, err := url.PathUnescape(segment)
	if err != nil || strings.TrimSpace(ref) == "" {
		return "", false
	}
	return ref, true
}

// requireDockerConfirm is §4.7's confirm dispatch for the Docker targets whose
// id travels in the path or query. Container and image removal repeat the path
// target; prune has no single target and uses the fixed literal "prune" (any
// case on the wire, the canonical PRUNE to dockerctl).
func requireDockerConfirm(w http.ResponseWriter, r *http.Request, tool, rid string) bool {
	if tool == apiToolDockerImagePrune || tool == apiToolDockerContainerPrune ||
		tool == apiToolDockerVolumePrune || tool == apiToolDockerNetworkPrune ||
		tool == apiToolDockerBuildPrune {
		return requireDockerPruneConfirm(w, r, rid)
	}
	target := dockerConfirmTarget(r, tool)
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"removing this Docker object must repeat it in the query's confirm")
	case target == "" || confirm != target:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the target of this call")
	default:
		return true
	}
}

// requireDockerPruneConfirm is the fixed-string variant: there is no target id,
// so "prune" is the whole confirmation.
func requireDockerPruneConfirm(w http.ResponseWriter, r *http.Request, rid string) bool {
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"a Docker prune must repeat the literal prune in the query's confirm")
	case !strings.EqualFold(confirm, "prune"):
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm must be the literal prune")
	default:
		return true
	}
}

// dockerConfirmTarget derives the target from the route shape, never from the
// caller's claim. A container id never contains "/", so a deeper container path
// has no target; an image reference may contain "/", so the whole remainder is
// the target.
func dockerConfirmTarget(r *http.Request, tool string) string {
	if tool == apiToolDockerImageRemove {
		ref, _ := dockerImageRefFromPath(r)
		return ref
	}
	target := strings.TrimPrefix(r.URL.Path, apiPathContainers+"/")
	if target == "" || strings.Contains(target, "/") {
		return ""
	}
	return target
}
