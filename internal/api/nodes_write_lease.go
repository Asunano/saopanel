package api

// P8-4 write-lease failures on the BFF proxy surface. Every proxied mutation
// funnels its transport error through writeInventoryFailure, so one mapping
// here covers files, sites, cron, docker, database and the rest: a live foreign
// holder is a 423 with the holder/epoch (the browser can say who owns the
// node), and a panel that cannot evaluate the lease fails closed with 503.
// Reads never reach this mapping because the BFF guard bypasses GET/HEAD.
//
// The explicit admin force route (POST /api/nodes/{id}/writer-lease/force) is
// P8-4b2, and the operational control-anchor route
// (PUT /api/nodes/{id}/control-anchor) releases this panel's own lease before
// recording a desired panel; neither is part of this lease-enforcement slice.

import (
	"fmt"
	"net/http"
	"time"

	"saopanel/internal/bff"
)

// writeWriterLeaseConflict answers a *bff.WriterLeaseConflictError. 423 Locked
// is the WebDAV status for "the resource is locked by someone"; the error body
// carries the same fields an operator needs to decide whether to wait for the
// TTL or use the explicit force takeover.
func writeWriterLeaseConflict(w http.ResponseWriter, conflict *bff.WriterLeaseConflictError) {
	expires := ""
	if !conflict.ExpiresAt.IsZero() {
		expires = conflict.ExpiresAt.UTC().Format(time.RFC3339)
	}
	message := fmt.Sprintf("node %s is written by another panel", conflict.NodeID)
	if conflict.HolderPanelID != "" {
		message = fmt.Sprintf("node %s is written by panel %s", conflict.NodeID, conflict.HolderPanelID)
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

// writeWriterLeaseUnavailable answers a lease-evaluation failure. It is a 503,
// not a 502: the node may be perfectly healthy; this panel cannot prove it is
// allowed to write it. The code is distinct from agent_api_unavailable so the
// UI can tell "wait for the other panel" from "the panel cannot coordinate".
func writeWriterLeaseUnavailable(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "node_write_lease_unavailable",
		"the panel cannot confirm the node write lease")
}
