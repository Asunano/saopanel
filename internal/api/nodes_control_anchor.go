package api

// P8-4b2b operational control anchor. control_panel_id already exists on the
// node row; this endpoint records the operator's desired anchor and releases
// the master's writer lease so the agent can be restarted onto that panel. It
// never restarts or rebinds the agent itself: one agent has one control link,
// so the response says restart_required and the operator performs the restart
// out of band. Returning success without that flag would be a fake handoff.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/nodehub"
)

const controlAnchorBodyLimit = 4096

// ControlAnchorManager is the one mutating surface this route needs. Kept
// apart from NodeAdmin so a build without the registry answers 503 instead of
// pretending the anchor moved.
type ControlAnchorManager interface {
	SetControlAnchor(ctx context.Context, nodeID, desiredPanelID, holderPanelID string) (bool, error)
}

// nodeControlAnchorRequest is the typed confirmation. panel_id names the panel
// that should own the agent after the restart; confirm must repeat the node id.
type nodeControlAnchorRequest struct {
	PanelID string `json:"panel_id"`
	Confirm string `json:"confirm"`
}

// nodeControlAnchorResponse carries the updated node view plus the explicit
// restart flag. The flag is part of the contract, not UI copy.
type nodeControlAnchorResponse struct {
	Node            nodehub.NodeView `json:"node"`
	RestartRequired bool             `json:"restart_required"`
}

func (o Options) handleNodeControlAnchor(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	manager, ok := o.Nodes.(ControlAnchorManager)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "control anchor is not wired")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	req, code, message := readControlAnchorRequest(w, r)
	if code != "" {
		writeError(w, http.StatusUnprocessableEntity, code, message)
		return
	}
	if req.Confirm != id {
		writeError(w, http.StatusUnprocessableEntity, "confirm_mismatch", "confirm must repeat the node id")
		return
	}
	if strings.TrimSpace(o.PanelID) == "" {
		writeError(w, http.StatusServiceUnavailable, "internal", "panel identity is not configured")
		return
	}
	previous := ""
	if view, ok := admin.View(id); ok {
		previous = view.ControlPanelID
	}
	released, err := manager.SetControlAnchor(r.Context(), id, req.PanelID, o.PanelID)
	if err != nil {
		writeControlAnchorError(w, err)
		return
	}
	view, _ := admin.View(id)
	emitNodeIdentityAudit(r, "node.control_anchor", map[string]any{
		"node_id":                   id,
		"panel_id":                  req.PanelID,
		"previous_control_panel_id": previous,
		"lease_released":            released,
		"restart_required":          true,
	})
	writeJSON(w, http.StatusOK, nodeControlAnchorResponse{
		Node:            view,
		RestartRequired: true,
	})
}

// readControlAnchorRequest decodes and validates the body. A missing field is
// 422: the request is well-formed, it just did not name the desired panel or
// confirm the destructive intent.
func readControlAnchorRequest(w http.ResponseWriter, r *http.Request) (nodeControlAnchorRequest, string, string) {
	var req nodeControlAnchorRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, controlAnchorBodyLimit))
	if err := dec.Decode(&req); err != nil {
		return nodeControlAnchorRequest{}, "invalid_json", "invalid request body"
	}
	req.PanelID = strings.TrimSpace(req.PanelID)
	req.Confirm = strings.TrimSpace(req.Confirm)
	if req.PanelID == "" {
		return nodeControlAnchorRequest{}, "panel_id_required", "panel_id is required"
	}
	if req.Confirm == "" {
		return nodeControlAnchorRequest{}, "confirm_required", "confirm must repeat the node id"
	}
	return req, "", ""
}

func writeControlAnchorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, nodehub.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
	case errors.Is(err, nodehub.ErrPanelIDRequired):
		writeError(w, http.StatusUnprocessableEntity, "panel_id_required", "panel_id is required")
	case errors.Is(err, nodehub.ErrRegistryDisabled):
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
	default:
		var conflict *nodehub.LeaseConflictError
		if errors.As(err, &conflict) {
			writeNodeLeaseConflict(w, conflict)
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "cannot set node control anchor")
	}
}

// writeNodeLeaseConflict answers 423 with the holder/epoch the browser needs to
// tell "wait for the TTL" from "force takeover". It mirrors the BFF's
// writeWriterLeaseConflict body, but takes the nodehub error directly.
func writeNodeLeaseConflict(w http.ResponseWriter, conflict *nodehub.LeaseConflictError) {
	expires := ""
	if !conflict.ExpiresAt.IsZero() {
		expires = conflict.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	message := "node " + conflict.NodeID + " is written by another panel"
	if conflict.HolderPanelID != "" {
		message = "node " + conflict.NodeID + " is written by panel " + conflict.HolderPanelID
	}
	writeJSON(w, http.StatusLocked, errorEnvelope{OK: false, Error: errorBody{
		Code:          "node_write_lease_conflict",
		Message:       message,
		NodeID:        conflict.NodeID,
		HolderPanelID: conflict.HolderPanelID,
		Epoch:         conflict.Epoch,
		ExpiresAt:     expires,
	}})
}
