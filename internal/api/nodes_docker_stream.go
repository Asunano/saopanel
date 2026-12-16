package api

// The panel half of the container log follow: GET
// /api/v1/containers/{ref}/logs/stream (and the /nodes/{id}/v1 form).
//
// It is mounted before the generic Docker read wildcard so the request never
// reaches the buffered proxy: that proxy caps a body at 4 MiB and waits for
// the agent to finish, which a follow stream never does. The policy chain is
// the read chain — administrator, docker.enabled, node resolution, container
// allowlist — and only then does the BFF open the long-lived call. The body is
// copied unread, so a line still crosses the panel as soon as the agent wrote
// it.

import (
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const agentDockerLogsStreamSuffix = "/logs/stream"

// mountAgentDockerLogStreamRoutes registers the two address shapes with their
// own handler. Both accept every method; the handler answers 405 itself.
func mountAgentDockerLogStreamRoutes(r chi.Router, o Options) {
	for _, path := range []string{
		"/nodes/{id}/v1/containers/{ref}/logs/stream",
		"/v1/containers/{ref}/logs/stream",
	} {
		r.HandleFunc(path, o.handleAgentDockerLogStream)
	}
}

func (o Options) handleAgentDockerLogStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET opens a log stream")
		return
	}
	// The same order as the read proxy: admin, enabled, node, allowlist. A
	// disabled panel must not touch a node, and a denied container must not
	// open a stream that would be impossible to retract.
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	client, ok := o.streamBFF()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the panel BFF cannot open a stream")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	if !o.dockerContainerReadAllowed(w, r, id, addr) {
		return
	}
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := client.Stream(ctx, addr, bff.ProxyRequest{
		Method:   http.MethodGet,
		NodeID:   id,
		Path:     "/v1/containers/" + url.PathEscape(ref) + agentDockerLogsStreamSuffix,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	if resp.Body == nil {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent stream has no body")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	o.copyAgentStream(w, id, resp)
}
