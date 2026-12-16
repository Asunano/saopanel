package api

// /agent/tunnel is the P8-3 data-plane door: an agent dials it outbound with its
// nct_ credential and the panel multiplexes BFF calls over the socket. The
// upgrade, the credential check and NodeID binding live in internal/core/nodehub;
// the transport layer only guarantees the route exists, exactly as /agent does.

import "net/http"

// handleTunnel terminates the agent tunnel WebSocket at /agent/tunnel.
func (o Options) handleTunnel(w http.ResponseWriter, r *http.Request) {
	if o.Tunnel == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "agent tunnel is not wired")
		return
	}
	o.Tunnel.ServeHTTP(w, r)
}
