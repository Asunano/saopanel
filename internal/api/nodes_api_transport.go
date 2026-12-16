package api

// P8-7 operator switch for nodes.api_transport: loopback, tunnel or mtls.
//
// This is a desired-state write, not a live reroute. The BFF reads the row for
// routing, but the agent's API listener (loopback or mTLS) and its certificate
// material are deployment input, so the response always says
// restart_required and the UI must not claim the wire moved. This endpoint
// never verifies a certificate and never touches entry_mode, control_panel_id
// or the writer lease.
//
// loopback is the panel's own host fallback: the persisted node_api_addrs value
// is the node's own 127.0.0.1, so for a remote node it would resolve inside the
// panel and reach the wrong agent. Only the home node may select it; every
// other node must use tunnel or mtls.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/nodehub"
)

const apiTransportBodyLimit = 4096

// APITransportManager is the one write this route needs. Kept apart from
// NodeAdmin so a build with a read-only hub answers 503 instead of pretending
// the routing row changed.
type APITransportManager interface {
	SetAPITransport(ctx context.Context, nodeID, transport string) error
}

// nodeAPITransportRequest names the desired data plane and repeats the node id.
// The confirmation is the same typed guard the other operational switch uses:
// the change is not visible until an agent restart.
type nodeAPITransportRequest struct {
	Transport string `json:"transport"`
	Confirm   string `json:"confirm"`
}

// nodeAPITransportResponse carries the updated row and the explicit restart
// flag. The flag is part of the API contract, not UI copy.
type nodeAPITransportResponse struct {
	Node            nodehub.NodeView `json:"node"`
	RestartRequired bool             `json:"restart_required"`
}

func (o Options) handleNodeAPITransport(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	manager, ok := o.Nodes.(APITransportManager)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node api transport is not wired")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	req, code, message := readAPITransportRequest(w, r)
	if code != "" {
		writeError(w, http.StatusUnprocessableEntity, code, message)
		return
	}
	if req.Confirm != id {
		writeError(w, http.StatusUnprocessableEntity, "confirm_mismatch", "confirm must repeat the node id")
		return
	}
	view, ok := admin.View(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	if req.Transport == nodehub.APITransportLoopback && !view.Home {
		writeError(w, http.StatusUnprocessableEntity, "loopback_requires_home",
			"loopback is only available on the home node; choose tunnel or mtls for a remote node")
		return
	}
	previous := view.APITransport
	if err := manager.SetAPITransport(r.Context(), id, req.Transport); err != nil {
		writeAPITransportError(w, err)
		return
	}
	updated, _ := admin.View(id)
	emitNodeIdentityAudit(r, "node.api_transport", map[string]any{
		"node_id":            id,
		"previous_transport": previous,
		"transport":          req.Transport,
		"restart_required":   true,
	})
	writeJSON(w, http.StatusOK, nodeAPITransportResponse{
		Node:            updated,
		RestartRequired: true,
	})
}

// readAPITransportRequest decodes and checks the two fields. An unknown
// transport is 422 here and again in nodehub; the API layer owns the stable
// error code the UI keys on.
func readAPITransportRequest(w http.ResponseWriter, r *http.Request) (nodeAPITransportRequest, string, string) {
	var req nodeAPITransportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, apiTransportBodyLimit))
	if err := dec.Decode(&req); err != nil {
		return nodeAPITransportRequest{}, "invalid_json", "invalid request body"
	}
	req.Transport = strings.TrimSpace(req.Transport)
	req.Confirm = strings.TrimSpace(req.Confirm)
	switch req.Transport {
	case nodehub.APITransportLoopback, nodehub.APITransportTunnel, nodehub.APITransportMTLS:
	case "":
		return nodeAPITransportRequest{}, "invalid_api_transport",
			`transport is required ("loopback", "tunnel" or "mtls")`
	default:
		return nodeAPITransportRequest{}, "invalid_api_transport",
			`transport must be "loopback", "tunnel" or "mtls"`
	}
	if req.Confirm == "" {
		return nodeAPITransportRequest{}, "confirm_required", "confirm must repeat the node id"
	}
	return req, "", ""
}

func writeAPITransportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, nodehub.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
	case errors.Is(err, nodehub.ErrInvalidAPITransport):
		writeError(w, http.StatusUnprocessableEntity, "invalid_api_transport",
			`transport must be "loopback", "tunnel" or "mtls"`)
	case errors.Is(err, nodehub.ErrRegistryDisabled):
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "cannot set node api transport")
	}
}
