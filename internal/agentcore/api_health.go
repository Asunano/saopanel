package agentcore

import (
	"net/http"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// handleHealth answers GET /v1/health.
//
// It requires the bearer token like every other endpoint: §9.16 has no
// anonymous loopback exception, because the agent is a root-equivalent surface
// and an unauthenticated endpoint is still a probe/amplification target for
// local low-privilege processes. A deployment that needs anonymous liveness
// must add a separate /healthz that reports nothing but "200 ok"; this contract
// does not define one.
func (s *APIServer) handleHealth(w http.ResponseWriter, rid string) {
	// Health changes every second (uptime), so it is never cached.
	w.Header().Set("Cache-Control", "no-store")
	now := s.now().UTC()
	uptime := now.Sub(s.startedAt)
	if uptime < 0 {
		// A clock that stepped backwards must not publish a negative uptime.
		uptime = 0
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.Health{
			Status:          "ok",
			NodeID:          s.agent.NodeID(),
			AgentVersion:    s.agent.opts.Version,
			ProtocolVersion: protocol.Version,
			StartedAt:       s.startedAt,
			UptimeSec:       int64(uptime / time.Second),
		},
		RequestID: rid,
	})
}
