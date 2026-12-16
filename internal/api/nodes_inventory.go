package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

// InventoryBFF is the panel's outbound agent surface: the inventory snapshot
// and the general read proxy. It is an interface so the transport tests can pin
// status/body/error mapping without a socket, and so the api package depends on
// the bff client surface rather than its implementation. bff.Client satisfies
// it, and §14.6's failure mapping is shared by every method.
type InventoryBFF interface {
	Inventory(ctx context.Context, nodeID, addr, rawQuery, ifNoneMatch string) (bff.Response, error)
	Do(ctx context.Context, addr string, pr bff.ProxyRequest) (bff.Response, error)
}

// nodeInventorySource is the hub surface the inventory proxy needs: the durable
// row (for lifecycle) and the live loopback address (only while a session is
// online). NodeAdmin is deliberately not required; a read must work in builds
// that wire a lister without a registry admin surface.
type nodeInventorySource interface {
	View(id string) (nodehub.NodeView, bool)
	AgentAPIAddr(id string) (string, bool)
}

// handleNodeInventory proxies the node agent's GET /v1/inventory. The panel
// never synthesizes an inventory: it authenticates the caller, resolves the
// node from the registry, and forwards query and validator unchanged.
//
// Failure mapping is deliberate (docs/design/agent-api.md §14.6):
//   - unknown, invalid, retired or revoked node -> 404 node_not_found: a
//     terminal row has no agent API and must not stay addressable;
//   - no live address, missing token, or an agent 401 -> 503
//     agent_api_unavailable. An agent rejecting the panel's credential is a
//     panel↔agent wiring problem, never the browser's session;
//   - timeout -> 504; oversize body -> 502.
func (o Options) handleNodeInventory(w http.ResponseWriter, r *http.Request) {
	id, err := protocol.NormalizeNodeID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	addr, status, code, msg := o.inventoryTarget(id)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}

	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Inventory(ctx, id, addr, r.URL.RawQuery,
		strings.TrimSpace(r.Header.Get("If-None-Match")))
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeProxiedInventory(w, id, resp)
}

// inventoryTarget resolves the node and its live agent address, or the panel
// error that explains why it cannot. A successful result has an empty code.
func (o Options) inventoryTarget(id string) (addr string, status int, code, msg string) {
	src, ok := o.Nodes.(nodeInventorySource)
	if !ok {
		return "", http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node registry is not wired"
	}
	view, ok := src.View(id)
	if !ok {
		return "", http.StatusNotFound, "node_not_found", "no such node"
	}
	switch view.Lifecycle {
	case "retired", "revoked":
		return "", http.StatusNotFound, "node_not_found", "no such node"
	}
	if o.BFF == nil {
		return "", http.StatusServiceUnavailable, "agent_api_unavailable",
			"the panel BFF is not wired"
	}
	addr, ok = src.AgentAPIAddr(id)
	if !ok || strings.TrimSpace(addr) == "" {
		return "", http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent is not connected"
	}
	return addr, 0, "", ""
}

// writeInventoryFailure maps a BFF transport error onto a panel error. An agent
// 401 is handled by writeProxiedInventory: it is a status, not an error here.
func (o Options) writeInventoryFailure(w http.ResponseWriter, err error) {
	var leaseConflict *bff.WriterLeaseConflictError
	switch {
	case errors.As(err, &leaseConflict):
		writeWriterLeaseConflict(w, leaseConflict)
	case errors.Is(err, bff.ErrWriterLeaseUnavailable):
		writeWriterLeaseUnavailable(w)
	case errors.Is(err, bff.ErrReadOnly):
		writeError(w, http.StatusForbidden, "scope_denied", "read-only panel client")
	case errors.Is(err, bff.ErrUpstreamTimeout):
		writeError(w, http.StatusGatewayTimeout, "upstream_timeout",
			"the node agent did not answer in time")
	case errors.Is(err, bff.ErrResponseTooLarge):
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent response exceeds the panel limit")
	case errors.Is(err, bff.ErrAgentAPIUnavailable):
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent API is unavailable")
	default:
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent request failed")
	}
}

// writeProxiedInventory copies the agent status and JSON body. Only the headers
// §14.3 allows are forwarded; Set-Cookie and Location are never among them.
func (o Options) writeProxiedInventory(w http.ResponseWriter, id string, resp bff.Response) {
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.Status)
	if len(resp.Body) > 0 {
		if _, err := w.Write(resp.Body); err != nil {
			// The status line is gone; the access log still records bytes.
			o.Logger.Debug("write node inventory response", "node", id, "err", err)
		}
	}
}
