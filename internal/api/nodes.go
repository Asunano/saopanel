package api

import (
	"net/http"
	"time"

	"saopanel/internal/core/nodehub"
)

// NodeLister is the hub surface GET /api/nodes needs. Kept as an interface so
// the transport tests can serve a fixed list without a WebSocket.
type NodeLister interface {
	List() []nodehub.NodeView
	OfflineAfter() time.Duration
}

// nodesResponse is the /api/nodes body. status is the field clients act on:
// "online" | "offline". offline_after_sec is published so the UI never has to
// hard-code the staleness rule.
type nodesResponse struct {
	Nodes           []nodehub.NodeView `json:"nodes"`
	Count           int                `json:"count"`
	OfflineAfterSec int                `json:"offline_after_sec"`
}

func (o Options) handleNodes(w http.ResponseWriter, r *http.Request) {
	if o.Nodes == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "node hub is not wired")
		return
	}
	nodes := o.Nodes.List()
	writeJSON(w, http.StatusOK, nodesResponse{
		Nodes:           nodes,
		Count:           len(nodes),
		OfflineAfterSec: int(o.Nodes.OfflineAfter() / time.Second),
	})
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
