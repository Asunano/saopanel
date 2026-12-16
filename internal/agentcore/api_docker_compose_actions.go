package agentcore

// The P10 T2 compose update handlers. They share writeComposeResult and the
// confirmation helpers with the save/apply routes in api_docker_compose.go.

import (
	"net/http"

	"saopanel/pkg/protocol"
)

// handleComposeSimple answers the three no-body update verbs. They only read the
// stored file; none of them takes a path or an image reference from the panel.
func (s *APIServer) handleComposeSimple(w http.ResponseWriter, r *http.Request,
	rid, project string, action string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{Action: action, Project: project})
}

// handleComposeRebuild answers POST /v1/compose/{project}/rebuild?confirm=. The
// account must repeat the project: a rebuild recreates every service, so a
// token alone must not decide which stack is replaced.
func (s *APIServer) handleComposeRebuild(w http.ResponseWriter, r *http.Request, rid, project string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	if !checkComposeConfirm(w, rid, project, composeQueryConfirm(r)) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeRebuild, Project: project, Confirm: project,
	})
}
