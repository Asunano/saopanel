package api

// P4a: the Docker container read/write surface. The read half is the generic
// agent read proxy (nodes_proxy.go) with "docker" and "containers" in
// agentReadKinds; this file owns the four container mutations and the host
// installer, so a create, container action, rename, removal or install can
// never turn into a buffered read.
//
// The agent checks the approval tool and risk class against its own route
// (agent-api §9.9), so the shapes here are exact: create and the four
// start/stop/restart/rename POSTs share docker.container (write), a removal is
// docker.container.remove (destructive) and repeats the path's target in
// ?confirm=, and POST /v1/docker/host/install is docker.host.install
// (destructive) whose body repeats "install". Everything else is a 405, never a
// forward for the agent to reject.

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
	// agentContainersBase is the agent container collection shared by the
	// reads, the create and the three item writes.
	agentContainersBase = "/v1/containers"
	// agentDockerContainerTool is the approval id of the create and the four
	// start/stop/restart/rename POSTs; the agent's route table names it for
	// those routes.
	agentDockerContainerTool = "docker.container"
	// agentDockerContainerRemoveTool is the removal's destructive id. The
	// claims must repeat the tool verbatim.
	agentDockerContainerRemoveTool = "docker.container.remove"
	// dockerAgentWriteMargin is the panel's slack over the agent's own Docker
	// context. The agent bounds a daemon call with dockerctl.Timeout (and the
	// module wrapper adds 5s on top in internal/modules/docker/agent.go), so a
	// panel budget of the same duration would answer 504 while the daemon is
	// still working — a stop may be waiting out Docker's 10s SIGTERM grace.
	dockerAgentWriteMargin = 5 * time.Second
	// agentDockerHostInstallTimeout bounds the host installer. It answers 202
	// before the install runs, but the answer still crosses the agent's HTTP
	// stack: give it a budget far above any daemon call, not the 5s default.
	agentDockerHostInstallTimeout = 120 * time.Second
	// agentDockerHostMirrorTimeout covers the daemon restart and the
	// `docker info` verification the agent performs after the write.
	agentDockerHostMirrorTimeout = 150 * time.Second
	// agentDockerHostUninstallTimeout covers a package purge and the agent's
	// rollback path: apt/dnf can take minutes on a slow host, and the agent's
	// worst case is 363s, so a premature 504 would hide a running removal.
	agentDockerHostUninstallTimeout = 370 * time.Second
	// agentDockerHostServiceTimeout covers the init system call and the agent's
	// post-verb socket wait (start/restart up to 30s, stop up to 30s).
	agentDockerHostServiceTimeout = 150 * time.Second
)

// dockerContainerActions is the fixed lifecycle and rename vocabulary. The
// agent validates the action word again, but matching it here keeps an
// approval from being minted for a path that is not the documented route.
var dockerContainerActions = map[string]bool{
	"start":   true,
	"stop":    true,
	"restart": true,
	"rename":  true,
}

// agentDockerWrite is one allowed mutation: the tool the signed approval names
// and the risk class the agent checks it against.
type agentDockerWrite struct{ tool, risk string }

// dockerWriteRoute is one allowed container write: the shared approval route
// plus the panel's budget for the whole call. The budget must outlast the
// agent's own Docker context; a zero value would fall back to the BFF's 5s
// default and turn a slow daemon call into a premature 504.
type dockerWriteRoute struct {
	agentDockerWrite
	timeout time.Duration
}

// handleAgentDockerWrite proxies the container writes and the host installer.
// Node resolution and failure mapping are the read proxy's; this adds the exact
// route table and the 4 MiB body bound for the POSTs.
//
// A removal has no body: its typed confirmation travels in ?confirm=, which is
// forwarded untouched and covered by the approval hash through the request
// target. The agent compares it to the path's container; a missing or wrong
// value stays the agent's 422 instead of a second panel policy.
func (o Options) handleAgentDockerWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDockerWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented Docker container write endpoints are proxied")
		return
	}
	if !strings.HasPrefix(agentPath, "/v1/docker/host/") && !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	var body []byte
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		body, ok = readAgentWriteBody(w, r)
		if !ok {
			return
		}
	}
	body, ok = o.dockerWriteBodyAllowed(w, r, agentPath, id, addr, body, route.timeout)
	if !ok {
		return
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

// agentDockerHostWritePath is the host settings/install half of the write
// table. It answers false for a wrong method so the caller's 405 stays the one
// documented answer, not a forward the agent would refuse.
func agentDockerHostWritePath(r *http.Request) (string, dockerWriteRoute, bool) {
	if r.URL.Path == "/v1/docker/host/service" || strings.HasSuffix(r.URL.Path, "/v1/docker/host/service") {
		if r.Method != http.MethodPost {
			return "", dockerWriteRoute{}, false
		}
		return "/v1/docker/host/service", dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{"docker.host.service", bff.ApprovalRiskDestructive},
			timeout:          agentDockerHostServiceTimeout,
		}, true
	}
	if r.URL.Path == "/v1/docker/host/mirror" || strings.HasSuffix(r.URL.Path, "/v1/docker/host/mirror") {
		if r.Method != http.MethodPut {
			return "", dockerWriteRoute{}, false
		}
		return "/v1/docker/host/mirror", dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{"docker.host.mirror", bff.ApprovalRiskWrite},
			timeout:          agentDockerHostMirrorTimeout,
		}, true
	}
	if r.URL.Path == "/v1/docker/host/uninstall" || strings.HasSuffix(r.URL.Path, "/v1/docker/host/uninstall") {
		if r.Method != http.MethodPost {
			return "", dockerWriteRoute{}, false
		}
		return "/v1/docker/host/uninstall", dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{"docker.host.uninstall", bff.ApprovalRiskDestructive},
			timeout:          agentDockerHostUninstallTimeout,
		}, true
	}
	if r.URL.Path == "/v1/docker/host/install" || strings.HasSuffix(r.URL.Path, "/v1/docker/host/install") {
		if r.Method != http.MethodPost {
			return "", dockerWriteRoute{}, false
		}
		return "/v1/docker/host/install", dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{"docker.host.install", bff.ApprovalRiskDestructive},
			timeout:          agentDockerHostInstallTimeout,
		}, true
	}
	return "", dockerWriteRoute{}, false
}

// agentDockerWritePath rebuilds the agent path and checks the exact
// method/path pair. Four shapes exist: POST /v1/docker/host/install (the host
// installer, reached through the docker kind), POST /v1/containers (create with
// a DockerCreateSpec body), DELETE /v1/containers/{id} and
// POST /v1/containers/{id}/{start|stop|restart|rename}. The collection is
// reached only by POST: a GET/HEAD there is the list read, which the read proxy
// serves before this handler runs. A trailing slash, an empty segment, a dot
// segment or a deeper path names no documented write and answers 405.
func agentDockerWritePath(r *http.Request) (string, dockerWriteRoute, bool) {
	if path, route, ok := agentDockerHostWritePath(r); ok {
		return path, route, true
	}
	rest := chi.URLParam(r, "*")
	if rest == "" {
		// chi hands the catch-all an empty remainder both for the exact mount
		// and for a trailing slash, so the path itself decides: only the
		// pre-trailing-slash collection is the create route.
		if !strings.HasSuffix(r.URL.Path, agentContainersBase) {
			return "", dockerWriteRoute{}, false
		}
		return agentContainersBase, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerContainerTool, bff.ApprovalRiskWrite},
			timeout:          dockerctl.Timeout(protocol.DockerActionCreate) + dockerAgentWriteMargin,
		}, r.Method == http.MethodPost
	}
	segs := strings.Split(rest, "/")
	for _, seg := range segs {
		if seg == "" {
			return "", dockerWriteRoute{}, false
		}
	}
	id, ok := agentDockerContainerID(segs[0], r.URL.RawPath != "")
	if !ok {
		return "", dockerWriteRoute{}, false
	}
	switch {
	case len(segs) == 1 && r.Method == http.MethodDelete:
		return agentContainersBase + "/" + id, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerContainerRemoveTool, bff.ApprovalRiskDestructive},
			timeout:          dockerctl.Timeout(protocol.DockerActionRemove) + dockerAgentWriteMargin,
		}, true
	case len(segs) == 2 && r.Method == http.MethodPost && dockerContainerActions[segs[1]]:
		return agentContainersBase + "/" + id + "/" + segs[1], dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerContainerTool, bff.ApprovalRiskWrite},
			timeout:          dockerctl.Timeout(segs[1]) + dockerAgentWriteMargin,
		}, true
	default:
		return "", dockerWriteRoute{}, false
	}
}

// agentDockerContainerID decodes the one path segment naming a container. chi
// hands back the escaped path when the request's RawPath is set (for example
// %2F or %3A) and the decoded path otherwise, so unescaping only in the first
// case decodes exactly once. A decoded slash means the request tried to name
// two segments, and a dot segment would let the agent walk a parent path; both
// are refused before an approval is minted.
func agentDockerContainerID(segment string, escaped bool) (string, bool) {
	id := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		id = decoded
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", false
	}
	return id, true
}
