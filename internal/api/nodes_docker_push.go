package api

// P4a-9: the registry push triple on the panel side. The three agent routes
// are proxied at both address shapes:
//
//	POST /v1/images/push         -> POST /api/v1/images/push (docker.image.push, write)
//	GET  /v1/images/push/status  -> GET  /api/v1/images/push/status (read, no approval)
//	POST /v1/images/push/cancel  -> POST /api/v1/images/push/cancel (docker.image.push.cancel, write)
//
// The start body carries the registry credential. The panel forwards it byte
// for byte because the approval hash binds those bytes, but never logs it and
// never lets a body over 4 MiB reach the BFF. Status is a read: like the other
// Docker reads it forwards only the read header whitelist and mints no token,
// and it needs the administrator role and docker.enabled like every other one.
// Node resolution, the no-home 409 and the agent 401 -> 503 mapping are the
// read proxy's (nodes_proxy.go).

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	agentDockerPushPath       = "/v1/images/push"
	agentDockerPushStatusPath = agentDockerPushPath + "/status"
	agentDockerPushCancelPath = agentDockerPushPath + "/cancel"

	// agentDockerPushTool starts an upload. The image stays local, but the
	// registry receives a new artifact, so the agent calls it a write.
	agentDockerPushTool = "docker.image.push"
	// agentDockerPushCancelTool stops the running upload; also a write.
	agentDockerPushCancelTool = "docker.image.push.cancel"
)

// mountAgentDockerPushRoutes mounts the three exact routes in both address
// shapes. The push namespace wildcard claims every other shape so it cannot
// fall into the generic image read/write proxy: a malformed push path is a 405
// from this surface, not a buffered read of another endpoint.
func mountAgentDockerPushRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/images/push", "/v1/images/push"} {
		r.HandleFunc(prefix, o.handleAgentDockerPushStart)
		r.HandleFunc(prefix+"/status", o.handleAgentDockerPushStatus)
		r.HandleFunc(prefix+"/cancel", o.handleAgentDockerPushCancel)
		r.HandleFunc(prefix+"/*", rejectAgentDockerPush)
	}
}

// handleAgentDockerPushStart proxies POST /api/v1/images/push. The body is
// buffered at most 4 MiB before an approval is minted; the bytes are forwarded
// unchanged because the agent hashes exactly what the panel approved.
func (o Options) handleAgentDockerPushStart(w http.ResponseWriter, r *http.Request) {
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
	// P10 T3: a browser-sent registry_id is replaced with the saved credential.
	// The approval hashes the rewritten body; the id itself never reaches the
	// agent and the password never reaches the browser.
	body, ok = o.injectPushCredential(w, r, body)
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
		Path:      agentDockerPushPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerPushTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentDockerPushStatus proxies GET /api/v1/images/push/status. It is a
// read: no principal-specific approval, no body, and only the read headers. The
// Docker policy still applies, so a non-administrator or a disabled panel never
// learns what a node is pushing or to which registry.
func (o Options) handleAgentDockerPushStatus(w http.ResponseWriter, r *http.Request) {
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
		Path:     agentDockerPushStatusPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentDockerPushCancel proxies POST /api/v1/images/push/cancel. The
// route has no body; the approval names docker.image.push.cancel (write).
func (o Options) handleAgentDockerPushCancel(w http.ResponseWriter, r *http.Request) {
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
		Path:     agentDockerPushCancelPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentWriteHeaders),
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerPushCancelTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// rejectAgentDockerPush answers every shape below /v1/images/push that is not
// one of the three exact routes. It deliberately never resolves a node or mints
// an approval: the request is malformed before it names an action.
func rejectAgentDockerPush(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"only the documented Docker push endpoints are proxied")
}
