package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/nodehub"
)

// NodeLister is the hub surface GET /api/nodes needs. Kept as an interface so
// the transport tests can serve a fixed list without a WebSocket.
type NodeLister interface {
	List() []nodehub.NodeView
	OfflineAfter() time.Duration
}

// NodeAdmin is the mutating half of the hub. It is deliberately separate from
// NodeLister: read-only fakes stay valid, while POST/DELETE/home answer 503
// when a build wires a lister without a registry.
type NodeAdmin interface {
	NodeLister
	HomeNodeID() (string, bool)
	View(id string) (nodehub.NodeView, bool)
	SetHomeNode(id string) error
	CreateNode(ctx context.Context, in nodehub.CreateInput) (nodehub.NodeRecord, error)
	RetireNode(ctx context.Context, id string) error
	// SetEntryMode persists the user entry choice. It must not touch the
	// agent control anchor or the writer lease; the control anchor is its own
	// explicit operational restart endpoint.
	SetEntryMode(ctx context.Context, id, mode, publicURL, relayHost string) error
}

// nodesResponse is the /api/nodes body. status is the field clients act on:
// "online" | "offline". offline_after_sec is published so the UI never has to
// hard-code the staleness rule. home_node_id is the persisted default node.
type nodesResponse struct {
	Nodes           []nodehub.NodeView `json:"nodes"`
	Count           int                `json:"count"`
	OfflineAfterSec int                `json:"offline_after_sec"`
	HomeNodeID      string             `json:"home_node_id"`
}

// nodeEnvelope is the single-row result of POST /api/nodes.
type nodeEnvelope struct {
	Node nodehub.NodeView `json:"node"`
}

type nodeCreateRequest struct {
	NodeID   string            `json:"node_id"`
	Name     string            `json:"name"`
	Hostname string            `json:"hostname"`
	Labels   map[string]string `json:"labels"`
}

type nodeHomeRequest struct {
	NodeID string `json:"node_id"`
}

type nodeHomeResponse struct {
	HomeNodeID string `json:"home_node_id"`
}

func (o Options) handleNodes(w http.ResponseWriter, r *http.Request) {
	if o.Nodes == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "node hub is not wired")
		return
	}
	homeID := ""
	if hs, ok := o.Nodes.(interface{ HomeNodeID() (string, bool) }); ok {
		if id, ok := hs.HomeNodeID(); ok {
			homeID = id
		}
	}
	nodes := o.Nodes.List()
	writeJSON(w, http.StatusOK, nodesResponse{
		Nodes:           nodes,
		Count:           len(nodes),
		OfflineAfterSec: int(o.Nodes.OfflineAfter() / time.Second),
		HomeNodeID:      homeID,
	})
}

func (o Options) nodeAdmin() (NodeAdmin, bool) {
	admin, ok := o.Nodes.(NodeAdmin)
	return admin, ok
}

// handleNodeCreate reserves a pending/native row. The agent owns identity, so
// node_id is required and panel never allocates one.
func (o Options) handleNodeCreate(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	var req nodeCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	id := strings.TrimSpace(req.NodeID)
	if id == "" {
		writeError(w, http.StatusBadRequest, "node_id_required", "node_id is required")
		return
	}
	if len(id) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_node_id", "node_id must be at most 128 bytes")
		return
	}
	rec, err := admin.CreateNode(r.Context(), nodehub.CreateInput{
		NodeID:   id,
		Name:     strings.TrimSpace(req.Name),
		Hostname: strings.TrimSpace(req.Hostname),
		Labels:   req.Labels,
	})
	switch {
	case errors.Is(err, nodehub.ErrNodeExists):
		writeError(w, http.StatusConflict, "node_exists", "a node with this id is already registered")
		return
	case errors.Is(err, nodehub.ErrRegistryDisabled):
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "cannot create node")
		return
	}
	view, _ := admin.View(rec.NodeID)
	writeJSON(w, http.StatusCreated, nodeEnvelope{Node: view})
}

// handleNodeDelete soft-retires a node and answers 204. confirm must repeat the
// id so a stray click cannot retire a machine; the home node must be moved
// first. The row and every agent-owned byte stay where they are.
func (o Options) handleNodeDelete(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	if id == "" || confirm != id {
		writeError(w, http.StatusBadRequest, "confirm_required", "confirm must repeat the node id")
		return
	}
	if home, ok := admin.HomeNodeID(); ok && home == id {
		writeError(w, http.StatusConflict, "node_is_home", "move or clear the home node before retiring it")
		return
	}
	if err := admin.RetireNode(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, nodehub.ErrNodeNotFound):
			writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot retire node")
		}
		return
	}
	emitNodeIdentityAudit(r, "node.retired", map[string]any{"node_id": id})
	w.WriteHeader(http.StatusNoContent)
}

// handleNodeHome sets or clears panel_settings.home_node_id. An empty node_id
// clears it, which is how an operator opts into the strict (node-required)
// mode P1-6 adds.
func (o Options) handleNodeHome(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	var req nodeHomeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	id := strings.TrimSpace(req.NodeID)
	if err := admin.SetHomeNode(id); err != nil {
		switch {
		case errors.Is(err, nodehub.ErrNodeNotFound):
			writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		case errors.Is(err, nodehub.ErrNodeRetired), errors.Is(err, nodehub.ErrNodeRevoked):
			writeError(w, http.StatusConflict, "node_not_selectable", "a retired or revoked node cannot be home")
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot set home node")
		}
		return
	}
	writeJSON(w, http.StatusOK, nodeHomeResponse{HomeNodeID: id})
}

// handleAgent terminates the agent WebSocket at /agent. The upgrade itself
// happens in the hub; the transport only guarantees the route exists.
func (o Options) handleAgent(w http.ResponseWriter, r *http.Request) {
	if o.Agent == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "agent link is not wired")
		return
	}
	o.Agent.ServeHTTP(w, r)
}
