package api

// P4a-7d: the Docker network and volume write surface. The reads are the
// generic agent read proxy (nodes_proxy.go) with "networks" and "volumes" in
// agentReadKinds; this file owns the four mutations, so a create or removal can
// never turn into a buffered read.
//
// The agent checks the approval tool and risk class against its own route
// (agent-api §9.9), so the shapes here are exact: POST /v1/networks and
// POST /v1/volumes are docker.network and docker.volume (write), while
// DELETE /v1/networks/{id} and DELETE /v1/volumes/{name} are the matching
// .delete ids (destructive). Everything else is a 405, never a forward for the
// agent to reject.
//
// A removal's typed confirmation travels in ?confirm=, which is forwarded
// untouched and covered by the approval hash through the request target. The
// agent compares it to the resolved object; a missing or wrong value stays the
// agent's 422 instead of a second panel policy. A create's JSON body is
// forwarded byte for byte because the approval hash binds exactly those bytes.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// agentNetworksBase and agentVolumesBase are the agent collections shared
	// by the read proxy and these writes.
	agentNetworksBase = "/v1/networks"
	agentVolumesBase  = "/v1/volumes"
	// The four tool ids the agent's route table names for these paths.
	agentDockerNetworkTool       = "docker.network"
	agentDockerNetworkDeleteTool = "docker.network.delete"
	agentDockerVolumeTool        = "docker.volume"
	agentDockerVolumeDeleteTool  = "docker.volume.delete"
)

// handleAgentDockerObjectsWrite proxies the network and volume writes. Node
// resolution and failure mapping are the read proxy's; this adds the exact
// route table, the 4 MiB body bound for the two POSTs and the per-action budget
// (the agent's own daemon budget plus the shared margin).
func (o Options) handleAgentDockerObjectsWrite(w http.ResponseWriter, r *http.Request, kind string) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDockerObjectsWritePath(kind, r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented Docker network and volume write endpoints are proxied")
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	var body []byte
	if r.Method == http.MethodPost {
		body, ok = readAgentWriteBody(w, r)
		if !ok {
			return
		}
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   route.timeout,
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentDockerObjectsWritePath rebuilds the agent path and checks the exact
// method/path pair. Two shapes exist per collection: POST /v1/networks and
// DELETE /v1/networks/{id}. A trailing slash, an empty segment, a dot segment
// or a deeper path names no documented write and answers 405.
func agentDockerObjectsWritePath(kind string, r *http.Request) (string, dockerWriteRoute, bool) {
	base, create, remove := agentDockerObjectsKind(kind)
	if base == "" {
		return "", dockerWriteRoute{}, false
	}
	rest := chi.URLParam(r, "*")
	if rest == "" {
		if r.Method == http.MethodPost {
			return base, dockerWriteRoute{
				agentDockerWrite: agentDockerWrite{create, bff.ApprovalRiskWrite},
				timeout:          agentDockerObjectsTimeout(kind, false),
			}, true
		}
		return "", dockerWriteRoute{}, false
	}
	name, ok := agentDockerObjectName(rest, r.URL.RawPath != "")
	if !ok || r.Method != http.MethodDelete {
		return "", dockerWriteRoute{}, false
	}
	return base + "/" + name, dockerWriteRoute{
		agentDockerWrite: agentDockerWrite{remove, bff.ApprovalRiskDestructive},
		timeout:          agentDockerObjectsTimeout(kind, true),
	}, true
}

// agentDockerObjectsTimeout is the panel budget of one object write: the
// agent's own daemon budget for that action plus the shared margin, like the
// container and image writes. Without it a slow volume removal on a busy
// daemon would answer 504 at the BFF's 5s default while the agent still works.
func agentDockerObjectsTimeout(kind string, remove bool) time.Duration {
	switch {
	case kind == "networks" && !remove:
		return dockerctl.Timeout(protocol.DockerActionNetworkCreate) + dockerAgentWriteMargin
	case kind == "networks":
		return dockerctl.Timeout(protocol.DockerActionNetworkRemove) + dockerAgentWriteMargin
	case !remove:
		return dockerctl.Timeout(protocol.DockerActionVolumeCreate) + dockerAgentWriteMargin
	default:
		return dockerctl.Timeout(protocol.DockerActionVolumeRemove) + dockerAgentWriteMargin
	}
}

// agentDockerObjectsKind maps one proxied read kind onto its collection, create
// tool and delete tool. An unknown kind is never a write.
func agentDockerObjectsKind(kind string) (base, create, remove string) {
	switch kind {
	case "networks":
		return agentNetworksBase, agentDockerNetworkTool, agentDockerNetworkDeleteTool
	case "volumes":
		return agentVolumesBase, agentDockerVolumeTool, agentDockerVolumeDeleteTool
	default:
		return "", "", ""
	}
}

// agentDockerObjectName decodes the one path segment naming a network or
// volume. chi hands back the escaped path when the request's RawPath is set
// (for example %2F) and the decoded path otherwise, so unescaping only in the
// first case decodes exactly once. A decoded slash would name two segments, a
// backslash or a query/fragment byte would build a different agent target, and
// a dot segment would let the agent walk a parent path; all are refused before
// an approval is minted.
func agentDockerObjectName(segment string, escaped bool) (string, bool) {
	name := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		name = decoded
	}
	if strings.TrimSpace(name) == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\?#") {
		return "", false
	}
	return name, true
}
