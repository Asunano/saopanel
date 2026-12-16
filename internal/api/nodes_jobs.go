package api

// P4a-4: the node job surface. The read half (list, get, logs) is the generic
// agent read proxy in nodes_proxy.go with "jobs" in agentReadKinds; this file
// owns the one mutation, cancel, so an arbitrary POST under /v1/jobs can never
// turn into a buffered read.
//
// Cancel is the API's approval-free write (agent-api §4.7): stopping work
// reduces risk, so the BFF mints no token and the browser's X-Approval-Token is
// never forwarded. The body is still bounded like every other proxied POST, but
// the route is exact so retry, create and any unknown word answer 405.

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

const (
	// agentJobsBase is the agent collection path shared by every job route.
	agentJobsBase = "/v1/jobs"
	// agentJobCancelSegment is the only job action the panel proxies in P4;
	// retry is not part of this surface.
	agentJobCancelSegment = "cancel"
)

// handleAgentJobsWrite proxies POST /v1/jobs/{id}/cancel. Any other method or
// path is 405: the generic read handler already claimed GET/HEAD, so a write
// that is not this exact route is a client bug, not a read to forward.
func (o Options) handleAgentJobsWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, ok := agentJobCancelPath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST /v1/jobs/{id}/cancel is proxied")
		return
	}
	// The shared no-approval POST proxy reads the (normally empty) body through
	// the 4 MiB bound and forwards the agent's status/body unchanged.
	o.handleAgentSiteReadPost(w, r, agentPath)
}

// agentJobCancelPath rebuilds POST /v1/jobs/{id}/cancel and accepts nothing
// else. The id must be one non-empty, non-dot segment: a trailing slash, a
// deeper path, an empty id or "." / ".." names no cancellable job.
func agentJobCancelPath(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		return "", false
	}
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	if len(segs) != 2 || segs[1] != agentJobCancelSegment {
		return "", false
	}
	if segs[0] == "" || segs[0] == "." || segs[0] == ".." {
		return "", false
	}
	return agentJobsBase + "/" + segs[0] + "/" + agentJobCancelSegment, true
}
