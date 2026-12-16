package agentcore

// The three object list reads share one query vocabulary. They live beside the
// image surface but in their own file so the write routes stay inside the
// architecture file budget.

import (
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// handleDockerImages answers GET /v1/images?query=. dockerctl's image list is
// the daemon's top-level projection and has no intermediate-image flag, so
// all=1 is refused instead of being silently ignored.
func (s *APIServer) handleDockerImages(w http.ResponseWriter, r *http.Request, rid string) {
	q := r.URL.Query()
	all, ok := dockerBoolArg(w, rid, q.Get("all"))
	if !ok {
		return
	}
	if all {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerUnsupported,
			"镜像列表只返回顶层镜像，本后端不支持 all=1"))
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
		Action: protocol.DockerActionImages, Query: q.Get("query"),
		Limit: limit, Offset: offset,
	})
}

// handleDockerNetworks answers GET /v1/networks?query=&limit=&offset=.
func (s *APIServer) handleDockerNetworks(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeDockerListResult(w, r, rid, protocol.DockerActionNetworks)
}

// handleDockerVolumes answers GET /v1/volumes?query=&limit=&offset=.
func (s *APIServer) handleDockerVolumes(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeDockerListResult(w, r, rid, protocol.DockerActionVolumes)
}

// writeDockerListResult parses the shared list query for the three object
// lists. dockerctl filters and pages them locally, so the panel gets the same
// q/limit/offset vocabulary as containers.
func (s *APIServer) writeDockerListResult(w http.ResponseWriter, r *http.Request,
	rid, action string) {
	q := r.URL.Query()
	limit, ok := dockerIntArg(w, rid, q.Get("limit"))
	if !ok {
		return
	}
	offset, ok := dockerIntArg(w, rid, q.Get("offset"))
	if !ok {
		return
	}
	s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
		Action: action, Query: q.Get("query"), Limit: limit, Offset: offset,
	})
}
