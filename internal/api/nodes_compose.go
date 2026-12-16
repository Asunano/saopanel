package api

// P4a-7c: the Docker Compose read/write surface. The reads are the generic
// agent read proxy (nodes_proxy.go) with "compose" in agentReadKinds, so
// GET /v1/compose, /v1/compose/{project}/file and /v1/compose/{project}/logs
// are forwarded by that one handler; this file owns the five mutations, so a
// save, apply, up, down or remove can never turn into a buffered read.
//
// The agent checks the approval tool and risk class against its own route
// (agent-api §9.9), so the shapes here are exact: a save is
// PUT /v1/compose/{project} with docker.compose (write) and a {"yaml"} body,
// apply and up are POST /v1/compose/{project}/{apply|up} with the same tool,
// down is POST /v1/compose/{project}/down with docker.compose.down
// (destructive), and the project removal is DELETE /v1/compose/{project} with
// docker.compose.remove (destructive). Everything else is a 405, never a
// forward for the agent to reject.
//
// down is the project-wide member stop: it leaves containers, networks,
// volumes and the stored file in place, while remove deletes the project's
// containers, networks and stored file (volumes only with remove_volumes=1).
// Both take the typed confirmation from ?confirm=, forwarded untouched with
// remove_volumes; the query is part of the approval target, so the panel lets
// the agent's confirm_required/confirm_mismatch answer instead of inventing a
// second policy.
//
// A project is one path segment and travels in the path, never in a body.

import (
	"encoding/json"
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
	// agentComposeBase is the agent compose collection shared by the read
	// proxy and the five writes.
	agentComposeBase = "/v1/compose"
	// agentDockerComposeTool is the approval id of save, apply and up; the
	// agent's route table names it for PUT /v1/compose/{project} and
	// POST /v1/compose/{project}/{apply|up}.
	agentDockerComposeTool = "docker.compose"
	// agentDockerComposeDownTool is down's destructive id. The claims must
	// repeat the tool verbatim.
	agentDockerComposeDownTool = "docker.compose.down"
	// agentDockerComposeRemoveTool is the project removal's destructive id
	// (DELETE), a separate tool from the member stop.
	agentDockerComposeRemoveTool = "docker.compose.remove"
	// agentComposeApplyVerb, agentComposeUpVerb and agentComposeDownVerb are
	// the three POST verbs the agent claims under one project.
	agentComposeApplyVerb = "apply"
	agentComposeUpVerb    = "up"
	agentComposeDownVerb  = "down"
	// P10 T2: pull, force-recreate, restart and file backup.
	agentComposePullVerb    = "pull"
	agentComposeRebuildVerb = "rebuild"
	agentComposeRestartVerb = "restart"
	agentComposeBackupVerb  = "backup"
	// agentDockerComposeRebuildTool is rebuild's destructive id: it recreates
	// every service of the project and repeats the project in ?confirm=.
	agentDockerComposeRebuildTool = "docker.compose.rebuild"
)

// agentComposeWriteTimeout is the panel budget for every compose mutation.
// Save, apply and up run the CLI synchronously and may pull an image first (a
// real first start took 6.84s); the agent's own compose context is 2 minutes,
// so the panel must be at least that plus one margin instead of the BFF's 5s
// default.
var agentComposeWriteTimeout = dockerctl.Timeout(protocol.DockerActionComposeUp) + dockerAgentWriteMargin

// handleAgentComposeWrite proxies the compose writes. Node resolution and
// failure mapping are the read proxy's; this adds the exact route table and the
// 4 MiB body bound for every write.
//
// A save carries {"yaml"}; apply, up and down carry no body; and the DELETE
// removal carries none either, because confirm and remove_volumes travel in the
// query. Whatever the browser sent is read through the same bound and forwarded
// byte for byte, because the approval hash covers exactly those bytes.
func (o Options) handleAgentComposeWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentComposeWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented Docker Compose write endpoints are proxied")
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
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	timeout := route.timeout
	if r.Method == http.MethodPut && composeSavePulls(body) {
		// A save that asks for a pull runs `compose pull` before `up -d`, and
		// the agent bounds that pair with compose.pull's six minutes.
		timeout = dockerctl.Timeout(protocol.DockerActionComposePull) + dockerAgentWriteMargin
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   timeout,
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

// composeSavePulls reports whether a save body asks for a pull before the
// start. The field is the agent's own (DockerManageRequest.Pull) and the body
// is still forwarded byte for byte; an unparsable body stays on the plain save
// budget, because the agent answers 422 before it runs anything.
func composeSavePulls(body []byte) bool {
	var save struct {
		Pull bool `json:"pull"`
	}
	return json.Unmarshal(body, &save) == nil && save.Pull
}

// composeWriteRoute is agentDockerWrite plus the per-route budget. Pull and
// rebuild need six minutes (the agent's own ceiling), restart two, backup one;
// a single global timeout would either kill a slow pull or let a backup wait
// far beyond its agent budget.
type composeWriteRoute struct {
	agentDockerWrite
	timeout time.Duration
}

// agentComposeWritePath rebuilds the agent path and checks the exact
// method/path pair. Nine shapes exist: PUT /v1/compose/{project}, DELETE
// /v1/compose/{project}, and POST /v1/compose/{project}/{apply|up|down|pull|
// rebuild|restart|backup}. The collection
// itself, a trailing slash, an empty segment, a deeper path or an unknown verb
// names no documented write and answers 405.
func agentComposeWritePath(r *http.Request) (string, composeWriteRoute, bool) {
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return "", composeWriteRoute{}, false
	}
	segs := strings.Split(rest, "/")
	for _, seg := range segs {
		if seg == "" {
			return "", composeWriteRoute{}, false
		}
	}
	project, ok := agentComposeProject(segs[0], r.URL.RawPath != "")
	if !ok {
		return "", composeWriteRoute{}, false
	}
	path := agentComposeBase + "/" + project
	switch {
	case len(segs) == 1 && r.Method == http.MethodPut:
		return path, composeWriteRoute{
			agentDockerWrite{agentDockerComposeTool, bff.ApprovalRiskWrite},
			agentComposeWriteTimeout,
		}, true
	case len(segs) == 1 && r.Method == http.MethodDelete:
		// The removal repeats the project in ?confirm= and may ask for the
		// volumes; both stay in the raw query the approval hash covers.
		return path, composeWriteRoute{
			agentDockerWrite{agentDockerComposeRemoveTool, bff.ApprovalRiskDestructive},
			agentComposeWriteTimeout,
		}, true
	case len(segs) != 2 || r.Method != http.MethodPost:
		return "", composeWriteRoute{}, false
	}
	return composeVerbRoute(path, segs[1])
}

// composeVerbRoute maps one POST verb to its approval tool, risk and budget.
func composeVerbRoute(path, verb string) (string, composeWriteRoute, bool) {
	switch verb {
	case agentComposeApplyVerb, agentComposeUpVerb:
		return path + "/" + verb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeTool, bff.ApprovalRiskWrite},
			agentComposeWriteTimeout,
		}, true
	case agentComposeDownVerb:
		return path + "/" + verb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeDownTool, bff.ApprovalRiskDestructive},
			agentComposeWriteTimeout,
		}, true
	case agentComposePullVerb:
		return path + "/" + agentComposePullVerb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeTool, bff.ApprovalRiskWrite},
			dockerctl.Timeout(protocol.DockerActionComposePull) + dockerAgentWriteMargin,
		}, true
	case agentComposeRebuildVerb:
		return path + "/" + agentComposeRebuildVerb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeRebuildTool, bff.ApprovalRiskDestructive},
			dockerctl.Timeout(protocol.DockerActionComposeRebuild) + dockerAgentWriteMargin,
		}, true
	case agentComposeRestartVerb:
		return path + "/" + agentComposeRestartVerb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeTool, bff.ApprovalRiskWrite},
			dockerctl.Timeout(protocol.DockerActionComposeRestart) + dockerAgentWriteMargin,
		}, true
	case agentComposeBackupVerb:
		return path + "/" + agentComposeBackupVerb, composeWriteRoute{
			agentDockerWrite{agentDockerComposeTool, bff.ApprovalRiskWrite},
			dockerctl.Timeout(protocol.DockerActionComposeBackup) + dockerAgentWriteMargin,
		}, true
	default:
		return "", composeWriteRoute{}, false
	}
}

// agentComposeProject decodes the one path segment naming a project. chi hands
// back the escaped path when the request's RawPath is set (for example %2F or
// %3A) and the decoded path otherwise, so unescaping only in the first case
// decodes exactly once. A decoded slash would name two segments, a backslash or
// a query/fragment byte would build a different agent target, and a dot segment
// would let the agent walk a parent path; all are refused before an approval is
// minted. The character grammar stays the agent's docker_compose_invalid.
func agentComposeProject(segment string, escaped bool) (string, bool) {
	project := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		project = decoded
	}
	if project == "" || project == "." || project == ".." ||
		strings.ContainsAny(project, "/\\?#") {
		return "", false
	}
	return project, true
}
