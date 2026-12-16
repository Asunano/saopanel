package agentcore

// The two stats reads. GET /v1/docker/stats is the overview's batch sample;
// GET /v1/containers/{id}/stats is one container, answered from the agent's 60s
// cache unless the caller asks for a fresh sample with ?refresh=1.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const apiPathDockerStatsBatch = "/v1/docker/stats"

// dockerStatsRefresher is the optional uncached half of the Docker backend:
// the single-container read asks it for a new sample when the caller passes
// ?refresh=1. A backend without it keeps answering the cached read.
type dockerStatsRefresher interface {
	StatsNow(context.Context, string) (protocol.DockerStats, error)
}

// handleDockerStatsBatch answers GET /v1/docker/stats?ids=a,b&refresh=1. It is a
// read: no approval, no container allowlist (a list read has no single target),
// and the same admin + docker.enabled gate the rest of the v1 surface uses. The
// 64-entry ceiling and the 8s sampling budget live in dockerctl.
func (s *APIServer) handleDockerStatsBatch(w http.ResponseWriter, r *http.Request, rid string) {
	if !requireGET(w, r, rid) {
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	refresh := false
	if raw := strings.TrimSpace(r.URL.Query().Get("refresh")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
				"refresh 必须是 1/0 或 true/false"))
			return
		}
		refresh = value
	}
	req := protocol.DockerManageRequest{
		Action: protocol.DockerActionStatsBatch,
		IDs:    r.URL.Query().Get("ids"), Force: refresh,
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	data, err := mgr.Do(r.Context(), req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// handleDockerStats answers GET /v1/containers/{id}/stats[?refresh=1]. Without
// the switch the read is the cached one writeDockerResult dispatches (60s
// TTL); with it the backend samples again and replaces the cached entry. A
// backend that does not implement dockerStatsRefresher keeps the cached read.
func (s *APIServer) handleDockerStats(w http.ResponseWriter, r *http.Request, rid, id string) {
	refresh, ok := dockerRefreshArg(w, r, rid)
	if !ok {
		return
	}
	cached := protocol.DockerManageRequest{Action: protocol.DockerActionStats, ID: id}
	if !refresh {
		s.writeDockerResult(w, r, rid, cached)
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	sampler, ok := mgr.(dockerStatsRefresher)
	if !ok {
		s.writeDockerResult(w, r, rid, cached)
		return
	}
	if err := dockerctl.NormalizeManageRequest(&cached); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	ctx, cancel := dockerActionContext(r.Context(), cached.Action)
	defer cancel()
	data, err := sampler.StatsNow(ctx, cached.ID)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// dockerRefreshArg parses the single-container refresh switch. Only an absent
// value and "1" are accepted: any other spelling is a 422, never a silent
// fallback to the cached sample the caller wanted to bypass.
func dockerRefreshArg(w http.ResponseWriter, r *http.Request, rid string) (bool, bool) {
	switch strings.TrimSpace(r.URL.Query().Get("refresh")) {
	case "":
		return false, true
	case "1":
		return true, true
	}
	writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "refresh 只能是 1"))
	return false, false
}
