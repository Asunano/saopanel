package api

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

const agentLogTailStreamPath = "/v1/logs/tail/stream"

// agentReadKinds are the proxied agent read surfaces.
var agentReadKinds = []string{
	"files", "logs", "sites", "jobs", "services", "processes", "redis",
	"docker", "images", "networks", "volumes", "apps", "containers",
	"security", "firewall", "cron", "database", "compose",
}

// agentReadHeaders is the browser header whitelist: a validator or a range, never the panel's cookie, origin or forwarding.
var agentReadHeaders = []string{
	"If-None-Match", "If-Modified-Since", "Range", "X-Request-Id", "Accept",
}

// agentWriteHeaders is the read whitelist plus the mutation headers; X-Approval-Token is never forwarded.
var agentWriteHeaders = append(append([]string{}, agentReadHeaders...), "Content-Type", "If-Match", "Idempotency-Key")

// agentFileWriteRoutes is the exact write surface: one method and one tool per agent path.
var agentFileWriteRoutes = map[string]agentFileWrite{
	"/v1/files":               {http.MethodDelete, "files.delete"},
	"/v1/files/content":       {http.MethodPut, "files.write"},
	agentFileUploadPath:       {http.MethodPost, "files.upload"},
	"/v1/files/directories":   {http.MethodPost, "files.mkdir"},
	"/v1/files/rename":        {http.MethodPost, "files.rename"},
	"/v1/files/copy":          {http.MethodPost, "files.copy"},
	"/v1/files/move":          {http.MethodPost, "files.move"},
	"/v1/files/touch":         {http.MethodPost, "files.touch"},
	"/v1/files/delete":        {http.MethodPost, "files.delete.batch"},
	"/v1/files/chmod":         {http.MethodPost, "files.chmod"},
	"/v1/files/chown":         {http.MethodPost, "files.chown"},
	"/v1/files/compress":      {http.MethodPost, "files.compress"},
	"/v1/files/extract":       {http.MethodPost, "files.extract"},
	"/v1/files/trash/restore": {http.MethodPost, "files.trash.restore"},
	"/v1/files/trash/purge":   {http.MethodPost, "files.trash.purge"},
}

type agentFileWrite struct{ method, tool string }

func mountAgentReadRoutes(r chi.Router, o Options) {
	mountAgentLogsLifecycleRoutes(r, o)
	mountAgentClientKeysRoutes(r, o)
	mountClientKeysSyncRoutes(r, o)
	// The follow routes mount before the Docker read wildcard: an exact route
	// must win over /v1/containers/*, and the wildcard would buffer it.
	mountAgentDockerLogStreamRoutes(r, o)
	// Redis writes and the backup download must beat /v1/redis/*: the exact
	// routes keep a mutation or a stream out of the buffered read proxy.
	mountAgentRedisWriteRoutes(r, o)
	for _, kind := range agentReadKinds {
		h := http.Handler(o.handleAgentRead(kind))
		for _, prefix := range []string{"/nodes/{id}/v1/", "/v1/"} {
			r.Handle(prefix+kind, h)
			r.Handle(prefix+kind+"/*", h)
		}
	}
	// Exact paths (stream, downloads, restore) win over the catch-alls.
	mountAgentStreamRoutes(r, o)
	mountAgentDownloadRoutes(r, o)
	mountAgentDockerExportRoutes(r, o)
	mountAgentDockerBackupRoutes(r, o)
	mountAgentDockerPruneRoutes(r, o)
	mountAgentDockerStatusRoutes(r, o)
	mountAgentDockerPushRoutes(r, o)
	mountAgentDockerPullRoutes(r, o)
	mountAgentDatabaseBackupRoutes(r, o)
	mountDatabasePasswordRoutes(r, o)
	// Terminal has its own write/upgrade contract, so it mounts separately.
	mountAgentTerminalRoutes(r, o)
}

// agentWriteBodyMax is §2.6's 4 MiB small-write bound; the reader opens one byte wider so the first byte over is rejected.
const agentWriteBodyMax = 4 << 20

// handleAgentWrite proxies one file mutation: node resolution and failure
// mapping are handleAgentRead's, plus an exact method/path allowlist, a bounded
// body and a signed approval naming the route's tool.
func (o Options) handleAgentWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentFileWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented file write endpoints are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBodyFor(w, r, agentPath)
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval:  &bff.ApprovalRequest{NodeID: id, Tool: route.tool, Actor: agentWriteActor(r)},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentFileWritePath rebuilds the agent path and checks the exact method/path
// pair, so a POST to /v1/files/roots cannot turn into a buffered read.
func agentFileWritePath(r *http.Request) (string, agentFileWrite, bool) {
	agentPath := "/v1/files"
	if rest := chi.URLParam(r, "*"); rest != "" {
		agentPath += "/" + rest
	}
	route, ok := agentFileWriteRoutes[agentPath]
	return agentPath, route, ok && route.method == r.Method
}

// readAgentWriteBody buffers at most 4 MiB, so an oversize body is a 413 here
// instead of a BFF write error that would look like an unavailable node.
func readAgentWriteBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	return readBoundedBody(w, r, agentWriteBodyMax, "the request body exceeds 4 MiB")
}

// StreamBFF is the optional long-lived half of the outbound agent surface: a
// fake that only answers buffered reads still compiles, and a panel without a
// streaming BFF answers 503. bff.Client satisfies it.
type StreamBFF interface {
	Stream(ctx context.Context, addr string, pr bff.ProxyRequest) (*http.Response, error)
}

// mountAgentStreamRoutes mounts the SSE log tail in both address shapes. The
// route accepts every method so the handler answers 405 itself, instead of a
// POST being buffered for seconds by the read proxy before failing.
func mountAgentStreamRoutes(r chi.Router, o Options) {
	for _, path := range []string{"/nodes/{id}/v1/logs/tail/stream", "/v1/logs/tail/stream"} {
		r.HandleFunc(path, o.handleAgentLogStream)
	}
}

// handleAgentLogStream proxies GET /v1/logs/tail/stream: it resolves the node
// like the buffered reads and hands the body on unread, so the panel never
// decides where a log frame ends.
func (o Options) handleAgentLogStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET is supported here")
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
		Method:   http.MethodGet,
		NodeID:   id,
		Path:     agentLogTailStreamPath,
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

// streamBFF finds the streaming capability behind Options.BFF, which stays typed
// as the buffered interface so existing callers and fakes are untouched.
func (o Options) streamBFF() (StreamBFF, bool) {
	if o.BFF == nil {
		return nil, false
	}
	s, ok := o.BFF.(StreamBFF)
	return s, ok
}

// copyAgentStream forwards an agent SSE response without buffering it. Only the
// three stream headers cross; every other agent header stays behind. io.Copy's
// chunk becomes one write and one flush, and serve.go sets no WriteTimeout, so
// the browser disconnecting cancels r.Context() and aborts the copy.
func (o Options) copyAgentStream(w http.ResponseWriter, id string, resp *http.Response) {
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
	for _, name := range []string{"Content-Type", "Cache-Control", "X-Accel-Buffering"} {
		if v := resp.Header.Get(name); v != "" {
			h.Set(name, v)
		}
	}
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(flushWriter{w: w, rc: http.NewResponseController(w)}, resp.Body); err != nil {
		o.Logger.Debug("node agent stream ended", "node", id, "err", err)
	}
}

// flushWriter flushes after every chunk, which is what turns io.Copy into a
// stream: an SSE frame reaches the browser as soon as the agent sent it.
type flushWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err != nil {
		return n, err
	}
	return n, f.rc.Flush()
}

// agentReadNode resolves the node the request addresses: an explicit id from
// the path, or the persisted home node for /api/v1/.... Success has an empty code.
func (o Options) agentReadNode(r *http.Request) (id, addr string, status int, code, msg string) {
	raw := chi.URLParam(r, "id")
	if raw == "" {
		return o.homeAgentReadNode()
	}
	id, err := protocol.NormalizeNodeID(raw)
	if err != nil {
		return "", "", http.StatusNotFound, "node_not_found", "no such node"
	}
	addr, status, code, msg = o.inventoryTarget(id)
	return id, addr, status, code, msg
}

// homeAgentReadNode resolves the home node for /api/v1/.... Without one the
// request is ambiguous: guessing would hit a machine nobody chose, so it is 409.
func (o Options) homeAgentReadNode() (id, addr string, status int, code, msg string) {
	hs, ok := o.Nodes.(interface{ HomeNodeID() (string, bool) })
	if !ok {
		return "", "", http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node registry is not wired"
	}
	home, ok := hs.HomeNodeID()
	if !ok || strings.TrimSpace(home) == "" {
		return "", "", http.StatusConflict, "node_required", "select a home node first"
	}
	id, err := protocol.NormalizeNodeID(home)
	if err != nil {
		return "", "", http.StatusConflict, "node_required", "the home node id is not usable"
	}
	addr, status, code, msg = o.inventoryTarget(id)
	return id, addr, status, code, msg
}

// forwardAgentHeaders copies only the named whitelist, never a whole header set.
func forwardAgentHeaders(in http.Header, names []string) http.Header {
	out := make(http.Header, len(names))
	for _, name := range names {
		if v := in.Values(name); len(v) > 0 {
			out[http.CanonicalHeaderKey(name)] = append([]string(nil), v...)
		}
	}
	return out
}

// writeAgentReadResponse copies the agent status and body, including the
// 201/409/428 a write answers with, and the Content-Type the agent chose.
func (o Options) writeAgentReadResponse(w http.ResponseWriter, r *http.Request, id string, resp bff.Response) {
	// A BFF that returns no status is a wiring bug; writing it would panic
	// inside net/http, so turn it into the same failure a broken upstream gets.
	if resp.Status < 100 || resp.Status > 599 {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent response has no valid status")
		return
	}
	// Do not leak the agent's 401 as the panel's 401: the browser session is
	// still valid, the panel's node credential is not.
	if resp.Status == http.StatusUnauthorized {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent rejected the panel credential")
		return
	}
	if resp.ETag != "" {
		w.Header().Set("ETag", resp.ETag)
	}
	if resp.RetryAfter != "" {
		w.Header().Set("Retry-After", resp.RetryAfter)
	}
	if resp.Status == http.StatusNotModified {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	contentType := resp.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(resp.Status)
	if r.Method == http.MethodHead || len(resp.Body) == 0 {
		return
	}
	if _, err := w.Write(resp.Body); err != nil {
		// The status line is gone; the access log still records bytes.
		o.Logger.Debug("write node agent read response", "node", id, "err", err)
	}
}
