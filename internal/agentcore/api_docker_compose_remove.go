package agentcore

// P4a-7d: removing a compose project (docs/design/agent-api.md §9.9).
// DELETE /v1/compose/{project}?confirm=&remove_volumes= is compose.remove: the
// project's own removal, not a member action. It runs `compose down
// --remove-orphans` (plus --volumes when asked) and then deletes the stored file
// directory. It is destructive and repeats the path's project in the query's
// confirm, so the approval token alone cannot choose which project disappears.
//
// /v1/compose/{project} now serves two methods and a tool maps to exactly one:
// PUT is compose.save (api_docker_compose.go), DELETE is compose.remove (here).
// The split also keeps both files inside the 400-line architecture budget
// (lintarch rule 8). routeComposeProject is the one place that picks the method
// and runs the backend gate before the shared write pipeline.
//
// The query carries both parameters because it is what the approval hash and
// the §4.7 gate see, exactly like a container DELETE. A body is refused instead
// of ignored, so a client still sending the legacy {"confirm","remove_volumes"}
// body learns its parameters were not honoured.

import (
	"net/http"

	"saopanel/pkg/protocol"
)

// init registers the removal's one method; the shared write pipeline reads it.
func init() {
	writeToolMethod[apiToolDockerComposeRemove] = http.MethodDelete
}

// routeComposeProject owns /v1/compose/{project}: PUT saves the file and starts
// it, DELETE removes the project. Anything else is a 405 naming both methods. A
// node without a manager answers 503 before an approval is required, the same
// order every other docker write keeps.
func (s *APIServer) routeComposeProject(w http.ResponseWriter, r *http.Request, rid, project string) {
	switch r.Method {
	case http.MethodPut:
		s.routeComposeSave(w, r, rid, project)
	case http.MethodDelete:
		if _, ok := s.dockerBackend(w, rid); !ok {
			return
		}
		s.runComposeWrite(w, r, apiToolDockerComposeRemove, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleComposeRemove(w, r, rid, project)
			})
	default:
		writeMethodNotAllowed(w, rid, "PUT, DELETE")
	}
}

// handleComposeRemove answers DELETE /v1/compose/{project}?confirm=&remove_volumes=.
// remove_volumes defaults to false: the volumes usually hold the project's data,
// so only an explicit 1/true asks dockerctl for --volumes. The stored file is
// always removed. The confirm check repeats the gate's one for a server whose
// gate is disabled, and dockerctl compares the name again on the backend.
func (s *APIServer) handleComposeRemove(w http.ResponseWriter, r *http.Request, rid, project string) {
	if !readComposeJSON(w, r, rid, &struct{}{}) {
		return
	}
	removeVolumes, ok := dockerBoolArg(w, rid, r.URL.Query().Get("remove_volumes"))
	if !ok {
		return
	}
	if !checkComposeConfirm(w, rid, project, composeQueryConfirm(r)) {
		return
	}
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeRemove, Project: project,
		Confirm: project, RemoveVolumes: removeVolumes,
	})
}

// requireComposePathConfirm is §4.7 for the compose targets whose project
// travels in the path and repeats in ?confirm=: the member stop (compose.down)
// and the project removal (compose.remove). The query is part of the approval
// target, so the gate needs no body and never touches r.Body.
func requireComposePathConfirm(w http.ResponseWriter, r *http.Request, rid string) bool {
	project, ok := composeProjectFromPath(r)
	if !ok {
		return writeConfirmError(w, rid, "confirm_required",
			"this compose call has no project in its path to confirm")
	}
	return checkComposeConfirm(w, rid, project, composeQueryConfirm(r))
}
