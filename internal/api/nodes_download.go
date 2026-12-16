package api

// P2b download: the one agent read whose success is a file body, not a JSON
// envelope. It is streamed, not buffered: the BFF's buffered Do has a 4 MiB
// response bound and a 5s budget, neither of which a download may inherit, so
// this route uses the same unread-body contract as the log tail stream.
//
// The route is its own file because nodes_proxy.go is at the 400-line
// architecture budget (lintarch rule 8). The routing hook stays there, next to
// the catch-alls it has to beat: a static path wins over /v1/files/* and
// /v1/logs/*, which is what keeps a download out of the buffering read proxy.

import (
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentFileDownloadPath is the agent endpoint the panel exposes unchanged.
	agentFileDownloadPath = "/v1/files/download"
	// agentPanelBackupDownloadPath is a panel self-backup database, which lives
	// under the logs tree because its status and run reads do. It is a file
	// body too: hundreds of MiB, so it needs the same unread-body route rather
	// than the /v1/logs/* JSON read proxy.
	agentPanelBackupDownloadPath = "/v1/logs/panel-backups/download"
)

// agentDownloadPaths are the agent endpoints whose success is a file body, not
// a JSON envelope. They share one contract: stream the body and keep the
// browser headers that name, resume or revalidate the file.
var agentDownloadPaths = []string{agentFileDownloadPath, agentPanelBackupDownloadPath}

// agentDownloadHeaders is the browser header whitelist for a download: the
// range and the one validator that turn a repeat into a 206 or a 304.
var agentDownloadHeaders = []string{"Range", "If-Modified-Since"}

// agentDownloadResponseHeaders are the response headers a download keeps. The
// agent's Set-Cookie, Location and every other header stay behind.
var agentDownloadResponseHeaders = []string{
	"Content-Type", "Content-Length", "Content-Disposition", "Accept-Ranges",
	"Content-Range", "ETag", "Last-Modified", "Cache-Control", "X-Content-Type-Options",
}

// mountAgentDownloadRoutes mounts every download path in both address shapes.
// Each static route wins over the kind catch-all that would otherwise buffer the
// body: /v1/files/* for a file, /v1/logs/* for a panel backup. The handler
// answers the method check itself, so a write is a 405 from this route instead
// of a buffered read of the same path.
func mountAgentDownloadRoutes(r chi.Router, o Options) {
	for _, path := range agentDownloadPaths {
		h := o.agentDownloadHandler(path)
		for _, prefix := range []string{"/nodes/{id}", ""} {
			r.HandleFunc(prefix+path, h)
		}
	}
}

// agentDownloadHandler binds one agent download path to the shared proxy. The
// two downloads differ only in the path the agent sees; the streaming copy, the
// header whitelists and the failure mapping stay one implementation.
func (o Options) agentDownloadHandler(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		o.handleAgentDownload(w, r, path)
	}
}

// handleAgentDownload proxies one download and hands the body on unread: the
// panel never decides where a file ends, and a large file never lands in
// memory. Node resolution and failure mapping are the buffered reads' (§14.6):
// unknown node 404, no home node 409, unusable address or agent 401 -> 503,
// transport timeout 504.
func (o Options) handleAgentDownload(w http.ResponseWriter, r *http.Request, path string) {
	// A file download is the same full-root surface as the file reads; the
	// panel-backup download keeps its own owner/role gate elsewhere.
	if path == agentFileDownloadPath && !o.adminOK(w, r) {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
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
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := client.Stream(ctx, addr, bff.ProxyRequest{
		Method:   r.Method,
		NodeID:   id,
		Path:     path,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentDownloadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	if resp.Body == nil {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent download has no body")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	o.copyAgentDownload(w, r, id, resp)
}

// copyAgentDownload forwards a download without buffering it: the headers a
// browser needs to name, cache or resume the file cross, and nothing else.
// io.Copy moves the bytes as they arrive; a HEAD or a 304 has none to move.
func (o Options) copyAgentDownload(w http.ResponseWriter, r *http.Request, id string, resp *http.Response) {
	// A BFF that returns no status is a wiring bug; writing it would panic
	// inside net/http, so turn it into the same failure a broken upstream gets.
	if resp.StatusCode < 100 || resp.StatusCode > 599 {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent response has no valid status")
		return
	}
	// Do not leak the agent's 401 as the panel's 401: the browser session is
	// still valid, the panel's node credential is not.
	if resp.StatusCode == http.StatusUnauthorized {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent rejected the panel credential")
		return
	}
	h := w.Header()
	for _, name := range agentDownloadResponseHeaders {
		if v := resp.Header.Get(name); v != "" {
			h.Set(name, v)
		}
	}
	if resp.StatusCode == http.StatusNotModified {
		// RFC 7232 §4.1: a 304 carries no body, so a copied Content-Length
		// would contradict the status it belongs to.
		h.Del("Content-Length")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead || resp.StatusCode == http.StatusNotModified {
		return
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		o.Logger.Debug("node agent download ended", "node", id, "err", err)
	}
}
