package api

// P4a-8: the asynchronous pull triple on the panel side. The three agent
// routes are proxied at both address shapes:
//
//	POST /v1/images/pull/start  -> POST /api/v1/images/pull/start (docker.image.pull, write)
//	GET  /v1/images/pull/status -> GET  /api/v1/images/pull/status (read, no approval)
//	POST /v1/images/pull/cancel -> POST /api/v1/images/pull/cancel (docker.image.pull.cancel, write)
//
// The start body is bounded at 4 MiB and forwarded byte for byte because the
// approval hash binds those bytes. Status is a read: it forwards only the read
// header whitelist and mints no token, but it is still a Docker read, so it
// needs the administrator role and docker.enabled like every other one. Node
// resolution, the no-home 409 and the agent 401 -> 503 mapping are the read
// proxy's (nodes_proxy.go). The synchronous POST /api/v1/images/pull is owned by
// nodes_docker_images.go and is not touched here.

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	agentDockerPullPath       = "/v1/images/pull"
	agentDockerPullStartPath  = agentDockerPullPath + "/start"
	agentDockerPullStatusPath = agentDockerPullPath + "/status"
	agentDockerPullCancelPath = agentDockerPullPath + "/cancel"

	// agentDockerPullTool starts an async pull. It is the same id as the sync
	// pull; a token binds the method and target, so the two routes cannot
	// spend each other's tokens.
	agentDockerPullTool = "docker.image.pull"
	// agentDockerPullCancelTool stops the running pull; a state change, write.
	agentDockerPullCancelTool = "docker.image.pull.cancel"
)

// mountAgentDockerPullRoutes mounts the three exact routes in both address
// shapes. The pull namespace wildcard claims every other shape so it cannot
// fall into the generic image read/write proxy: a malformed pull path is a 405
// from this surface, not a buffered read of another endpoint.
func mountAgentDockerPullRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/images/pull", "/v1/images/pull"} {
		r.HandleFunc(prefix+"/start", o.handleAgentDockerPullStart)
		r.HandleFunc(prefix+"/status", o.handleAgentDockerPullStatus)
		r.HandleFunc(prefix+"/cancel", o.handleAgentDockerPullCancel)
		r.HandleFunc(prefix+"/*", rejectAgentDockerPull)
	}
}

// handleAgentDockerPullStart proxies POST /api/v1/images/pull/start. The body
// is buffered at most 4 MiB before an approval is minted; the bytes are
// forwarded unchanged because the agent hashes exactly what the panel approved.
// A 202 from the agent is passed through with the first progress snapshot.
func (o Options) handleAgentDockerPullStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	// P10 T3: a saved registry's credential is injected panel-side. The
	// approval below hashes the rewritten body, so the agent verifies exactly
	// what the panel approved.
	body, ok = o.injectPullCredential(w, r, body)
	if !ok {
		return
	}
	if o.BFF == nil {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent API is unavailable")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      agentDockerPullStartPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerPullTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentDockerPullStatus proxies GET /api/v1/images/pull/status. It is a
// read: no principal-specific approval, no body, and only the read headers. The
// Docker policy still applies, so a non-administrator or a disabled panel never
// learns what a node is pulling.
func (o Options) handleAgentDockerPullStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	if o.BFF == nil {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent API is unavailable")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:   r.Method,
		NodeID:   id,
		Path:     agentDockerPullStatusPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentDockerPullCancel proxies POST /api/v1/images/pull/cancel. The
// route has no body; the approval names docker.image.pull.cancel (write). A
// 409 from the agent (nothing running) is passed through unchanged.
func (o Options) handleAgentDockerPullCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	if o.BFF == nil {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent API is unavailable")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:   http.MethodPost,
		NodeID:   id,
		Path:     agentDockerPullCancelPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentWriteHeaders),
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerPullCancelTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// rejectAgentDockerPull answers every shape below /v1/images/pull that is not
// one of the three exact routes. It deliberately never resolves a node or mints
// an approval: the request is malformed before it names an action.
func rejectAgentDockerPull(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"only the documented Docker pull endpoints are proxied")
}
