package api

// Bulk Docker cleanup on the panel side. Four destructive routes, all POST and
// all taking the fixed confirmation literal "prune" in ?confirm=:
//
//	POST /api/v1/containers/prune
//	POST /api/v1/volumes/prune[?all=1]
//	POST /api/v1/networks/prune
//	POST /api/v1/build-cache/prune
//
// They are mounted as exact routes because the generic read proxy owns the
// collection wildcards; an exact pattern wins in chi, so "prune" is never
// mistaken for an object id. The agent re-checks the confirmation and the
// daemon decides what is unused.
//
// A container prune is special: the daemon deletes every stopped container, not
// only the ones this panel manages. With a restrictive allowlist that would
// destroy containers outside docker.allowed_containers, so the route is
// available only under allow_all; everything else is a 403 with that reason.
// Volumes, networks and the build cache are not container-scoped, so the
// allowlist does not apply to them.

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// agentDockerPruneTimeout is the agent's 90s prune budget plus one margin.
var agentDockerPruneTimeout = dockerctl.Timeout(protocol.DockerActionPrune) + dockerAgentWriteMargin

// dockerPruneRoute is one fixed cleanup path and its approval id.
type dockerPruneRoute struct {
	path, tool string
}

var dockerPruneRoutes = map[string]dockerPruneRoute{
	"containers":  {"/v1/containers/prune", "docker.container.prune"},
	"volumes":     {"/v1/volumes/prune", "docker.volume.prune"},
	"networks":    {"/v1/networks/prune", "docker.network.prune"},
	"build-cache": {"/v1/build-cache/prune", "docker.build.prune"},
}

// mountAgentDockerPruneRoutes mounts the four cleanups in both address shapes.
func mountAgentDockerPruneRoutes(r chi.Router, o Options) {
	for kind := range dockerPruneRoutes {
		h := http.Handler(o.handleAgentDockerPrune(kind))
		for _, prefix := range []string{"/nodes/{id}/v1/", "/v1/"} {
			r.Handle(prefix+kind+"/prune", h)
		}
	}
}

// handleAgentDockerPrune proxies one cleanup. It carries no body: the
// confirmation and optional all flag travel in the query, which is part of the
// approval target.
func (o Options) handleAgentDockerPrune(kind string) http.HandlerFunc {
	route := dockerPruneRoutes[kind]
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
				"only POST is supported here")
			return
		}
		if !o.adminOK(w, r) {
			return
		}
		if !o.dockerEnabledGate(w) {
			return
		}
		if kind == "containers" && o.Docker != nil && !o.Docker.AllowAll {
			writeError(w, http.StatusForbidden, "permission_denied",
				"清理已停止的容器会删除白名单之外的容器；请开启 docker.allow_all_containers 或逐个删除")
			return
		}
		id, addr, status, code, msg := o.agentReadNode(r)
		if code != "" {
			writeError(w, status, code, msg)
			return
		}
		ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
		resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
			Method:   http.MethodPost,
			NodeID:   id,
			Path:     route.path,
			RawQuery: r.URL.RawQuery,
			Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
			Timeout:  agentDockerPruneTimeout,
			Approval: &bff.ApprovalRequest{
				NodeID: id, Tool: route.tool,
				Risk: bff.ApprovalRiskDestructive, Actor: agentWriteActor(r),
			},
		})
		if err != nil {
			o.writeInventoryFailure(w, err)
			return
		}
		o.writeAgentReadResponse(w, r, id, resp)
	}
}
