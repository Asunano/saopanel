package agentcore

// Compose route helpers and the read-only storage endpoint. They live beside
// the compose surface rather than inside api_docker_compose.go so the route
// file keeps its budget and a project path is parsed in exactly one place.

import (
	"net/http"
	"strings"

	"saopanel/pkg/protocol"
)

// apiPathComposeStorage answers GET /v1/compose/storage. It is a read: the
// roots are the agent's own layout, never a caller-supplied path.
const apiPathComposeStorage = apiPathCompose + "/storage"

// handleComposeStorage returns the canonical Docker-owned roots. The request is
// routed through the same backend as the file verbs so a node without a
// compose manager answers 503 instead of a hard-coded path.
func (s *APIServer) handleComposeStorage(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeComposeResult(w, r, rid, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeStorage,
	})
}

// composePathSegments splits everything after /v1/compose/. A path outside the
// prefix is not this surface's.
func composePathSegments(p string) ([]string, bool) {
	if !strings.HasPrefix(p, apiPathCompose+"/") {
		return nil, false
	}
	return strings.Split(strings.TrimPrefix(p, apiPathCompose+"/"), "/"), true
}

// composeProjectFromPath reads the one project segment. The gate needs it from
// the route, never from the caller's body.
func composeProjectFromPath(r *http.Request) (string, bool) {
	segs, ok := composePathSegments(r.URL.Path)
	if !ok || len(segs) < 1 || !validComposeProjectSegment(segs[0]) {
		return "", false
	}
	return segs[0], true
}

// validComposeProjectSegment is the route-level single-segment rule: a project
// is non-empty and is neither "." nor "..". A slash cannot survive the split
// above — a caller that sends one produces a deeper path, which is 404 — and
// dockerctl.NormalizeProject re-checks the character grammar, so a name like
// "my proj" is 422 docker_compose_invalid rather than a route.
func validComposeProjectSegment(seg string) bool {
	return seg != "" && seg != "." && seg != ".."
}
