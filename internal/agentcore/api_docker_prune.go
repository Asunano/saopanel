package agentcore

// P4a-7e: bulk cleanup of the Docker objects that accumulate around containers.
// Served here: POST /v1/containers/prune, POST /v1/volumes/prune,
// POST /v1/networks/prune and POST /v1/build-cache/prune. Each route is
// destructive, takes the fixed confirmation literal "prune" in ?confirm=, and
// goes through the same backend / idempotency / approval pipeline as every other
// write.
//
// The daemon decides what is unused: containers must be stopped, networks must
// have no endpoints, volumes must not be mounted, and the build cache must be an
// unused record. The panel adds no force switch. Volumes have one extra switch:
// all=1 also removes unused *named* volumes, which is the only case where a
// prune can delete data an operator explicitly created, so it stays opt-in.

import (
	"net/http"
	"strings"

	"saopanel/pkg/protocol"
)

const (
	apiPathContainersPrune      = apiPathContainers + "/prune"
	apiPathVolumesPrune         = apiPathVolumes + "/prune"
	apiPathNetworksPrune        = apiPathNetworks + "/prune"
	apiPathBuildCachePrune      = "/v1/build-cache/prune"
	apiToolDockerContainerPrune = "docker.container.prune"
	apiToolDockerVolumePrune    = "docker.volume.prune"
	apiToolDockerNetworkPrune   = "docker.network.prune"
	apiToolDockerBuildPrune     = "docker.build.prune"
)

func init() {
	writeToolMethod[apiToolDockerContainerPrune] = http.MethodPost
	writeToolMethod[apiToolDockerVolumePrune] = http.MethodPost
	writeToolMethod[apiToolDockerNetworkPrune] = http.MethodPost
	writeToolMethod[apiToolDockerBuildPrune] = http.MethodPost
	toolRiskTable[apiToolDockerContainerPrune] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerVolumePrune] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerNetworkPrune] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerBuildPrune] = apiApprovalRiskDestructive
}

// routeDockerContainerPrune owns POST /v1/containers/prune. It is claimed before
// the container item route so "prune" is never read as a container id.
func (s *APIServer) routeDockerContainerPrune(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerContainerPrune, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			confirm, ok := dockerPruneConfirmArg(w, r, rid)
			if !ok {
				return
			}
			s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
				Action: protocol.DockerActionPruneContainers, Confirm: confirm,
			})
		})
}

// routeDockerStoragePrune serves the volume and network prunes. They share one
// shape because the only differences are the path, the tool and the all switch.
func (s *APIServer) routeDockerStoragePrune(w http.ResponseWriter, r *http.Request,
	rid, tool string, action string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, tool, rid, func(w http.ResponseWriter, r *http.Request, rid string) {
		confirm, ok := dockerPruneConfirmArg(w, r, rid)
		if !ok {
			return
		}
		req := protocol.DockerManageRequest{Action: action, Confirm: confirm}
		if action == protocol.DockerActionPruneVolumes {
			all, ok := dockerBoolArg(w, rid, r.URL.Query().Get("all"))
			if !ok {
				return
			}
			req.All = all
		}
		s.writeDockerResult(w, r, rid, req)
	})
}

// routeDockerBuildPrune owns POST /v1/build-cache/prune.
func (s *APIServer) routeDockerBuildPrune(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.dockerBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerBuildPrune, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			confirm, ok := dockerPruneConfirmArg(w, r, rid)
			if !ok {
				return
			}
			s.writeDockerResult(w, r, rid, protocol.DockerManageRequest{
				Action: protocol.DockerActionPruneBuildCache, Confirm: confirm,
			})
		})
}

// emitDockerPruneAudit records every bulk cleanup with the object count and the
// reclaimed bytes; a prune is not tied to one object, so the event names the
// action and the result carries the evidence.
func (s *APIServer) emitDockerPruneAudit(r *http.Request, req protocol.DockerManageRequest, data any) {
	tool, event := apiToolDockerContainerPrune, "docker.container.prune"
	switch req.Action {
	case protocol.DockerActionPruneVolumes:
		tool, event = apiToolDockerVolumePrune, "docker.volume.prune"
	case protocol.DockerActionPruneNetworks:
		tool, event = apiToolDockerNetworkPrune, "docker.network.prune"
	case protocol.DockerActionPruneBuildCache:
		tool, event = apiToolDockerBuildPrune, "docker.build.prune"
	}
	extra := map[string]any{"all": req.All}
	if result, ok := data.(protocol.DockerPruneResult); ok {
		extra["deleted"] = len(result.Deleted)
		extra["space_reclaimed"] = result.SpaceReclaimed
	}
	s.emitActionAudit(r, event, tool, "", extra)
}

// dockerPruneConfirmArg re-checks the fixed literal inside the handler, so a
// server whose approval gate is disabled still refuses a missing or wrong
// confirmation before the backend is called. It returns the canonical spelling.
func dockerPruneConfirmArg(w http.ResponseWriter, r *http.Request, rid string) (string, bool) {
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return "", writeConfirmError(w, rid, "confirm_required",
			"a Docker prune must repeat the literal prune in the query's confirm")
	case !strings.EqualFold(confirm, "prune"):
		return "", writeConfirmError(w, rid, "confirm_mismatch",
			"confirm must be the literal prune")
	default:
		return dockerImagePruneConfirm, true
	}
}
