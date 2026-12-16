package api

// P4c: the scheduled-task surface. The read half is the generic agent read
// proxy (nodes_proxy.go) with "cron" in agentReadKinds, so GET /v1/cron/tasks,
// GET /v1/cron/tasks/{id} and GET /v1/cron/runs keep the agent's ETag and its
// bodyless 304; this file owns the six mutations, so a POST, PUT or DELETE
// under /v1/cron can never turn into a buffered read or mint an approval for a
// path the agent does not serve.
//
// The agent checks the approval tool against its own route (agent-api §9.5):
// create, replace, remove, enable and disable carry cron.write, a manual run
// carries cron.run. Both are risk=write on the agent side (its toolRiskTable),
// so every route here names that class; claiming anything else would be the
// agent's approval_risk_mismatch.
//
// Every cron.write route except create is conditional: the agent requires
// If-Match (or the body's expected_version on PUT) and answers 428 without it.
// The panel does not restate that rule. If-Match is on the write header
// whitelist and travels untouched, so the agent's 428, 412 or 409 reaches the
// browser as it wrote it, for the same validator the browser read.

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentCronBase is the agent domain root shared by the reads and the
	// mutations.
	agentCronBase = "/v1/cron"
	// agentCronTasks is the task collection and the prefix of one task.
	agentCronTasks = agentCronBase + "/tasks"
	// agentCronWriteTool and agentCronRunTool are the approval ids the agent's
	// route table names (agent-api §9.5). The claims must repeat them verbatim.
	agentCronWriteTool = "cron.write"
	agentCronRunTool   = "cron.run"
)

// agentCronTaskWrite is the approval every route that writes a task row names:
// create, replace, remove, enable and disable are all cron.write.
var agentCronTaskWrite = agentCronWrite{
	tool: agentCronWriteTool, risk: bff.ApprovalRiskWrite,
}

// agentCronActions is the fixed action vocabulary of POST .../{id}/{action}.
// The agent answers 404 for any other word, but matching the table here keeps
// an approval from being minted for a path that is not the documented route.
// Enable and disable rewrite the row; run starts work, which is why the agent
// gives it its own tool.
var agentCronActions = map[string]agentCronWrite{
	"enable":  {tool: agentCronWriteTool, risk: bff.ApprovalRiskWrite},
	"disable": {tool: agentCronWriteTool, risk: bff.ApprovalRiskWrite},
	"run":     {tool: agentCronRunTool, risk: bff.ApprovalRiskWrite},
}

// agentCronWrite is one allowed mutation: the tool the signed approval names
// and the risk class the agent checks it against.
type agentCronWrite struct{ tool, risk string }

// handleAgentCronWrite proxies the five scheduled-task mutations. Node
// resolution and failure mapping are the read proxy's; this adds the exact
// route table, the 4 MiB body bound and the approval the agent's route expects.
func (o Options) handleAgentCronWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentCronWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented scheduled-task endpoints are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	// The approval hash binds these exact bytes, so the body is buffered on
	// every route: the create and replace POST/PUT carry the task, and a
	// DELETE or an action that carries nothing still cannot arrive unbounded.
	body, ok := readAgentWriteBody(w, r)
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

// agentCronWritePath rebuilds the agent route from the panel wildcard and
// accepts nothing else: the collection with POST, one task id with PUT or
// DELETE, or one task id plus one action word with POST. A trailing slash, an
// empty or dot segment, a deeper path, an unknown action word or any other
// method names no agent route, so it is a 405 before an approval exists.
func agentCronWritePath(r *http.Request) (string, agentCronWrite, bool) {
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	switch {
	case r.Method == http.MethodPost && len(segs) == 1 && segs[0] == "tasks":
		return agentCronTasks, agentCronTaskWrite, true
	case (r.Method == http.MethodPut || r.Method == http.MethodDelete) &&
		len(segs) == 2 && segs[0] == "tasks":
		id, ok := agentCronTaskID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentCronWrite{}, false
		}
		return agentCronTasks + "/" + id, agentCronTaskWrite, true
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "tasks":
		route, ok := agentCronActions[segs[2]]
		if !ok {
			return "", agentCronWrite{}, false
		}
		id, ok := agentCronTaskID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentCronWrite{}, false
		}
		return agentCronTasks + "/" + id + "/" + segs[2], route, true
	default:
		return "", agentCronWrite{}, false
	}
}

// agentCronTaskID decodes the one segment naming a task. chi hands back the
// request's own escaping when RawPath is set (a %2F, a %3A), so unescaping only
// in that case decodes exactly once and the BFF escapes the path again. A
// decoded slash names two segments, and a dot segment would let the agent walk
// a parent path; both are refused before an approval is minted. The id's own
// alphabet (no space, no quote, at most 64 bytes) is the agent's rule: it
// answers 422 there, so the panel does not restate it.
func agentCronTaskID(segment string, escaped bool) (string, bool) {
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
