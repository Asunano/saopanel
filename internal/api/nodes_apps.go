package api

// P4b: the appstore surface. The read half is the generic agent read proxy
// (nodes_proxy.go) with "apps" in agentReadKinds, so GET /v1/apps and
// GET /v1/apps/{id} keep the agent's ETag and its bodyless 304; this file owns
// the six lifecycle actions and the signed-index refresh, so a POST under
// /v1/apps can never turn into a buffered read or mint an approval for a path
// the agent does not serve.
//
// The agent checks the approval tool against its own route (agent-api §9.3), so
// the split is exact: install/upgrade/uninstall carry apps.install,
// start/stop/reload apps.lifecycle, and POST /v1/apps/index/refresh carries
// appstore.index. All six actions are risk=write on the agent side
// (api_apps_write.go: uninstall waits for a destructive token that carries
// confirm=<app id>); the refresh is a write too, because it rewrites the node's
// verified catalogue. An action is a long task, so the agent queues a job and
// answers 202; the panel restates that job under its own address so the browser
// can follow it. The refresh is synchronous (200 with the index status), which
// is why no Location is synthesised for it: there is no job to follow.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentAppsBase is the agent app collection shared by the reads and the six
	// action writes.
	agentAppsBase = "/v1/apps"
	// agentAppsInstallTool authorises install, upgrade and uninstall: the
	// agent's route table names it for those three POSTs.
	agentAppsInstallTool = "apps.install"
	// agentAppsLifecycleTool authorises start, stop and reload, which only
	// rewrite the unit of an app row that already exists.
	agentAppsLifecycleTool = "apps.lifecycle"
	// agentAppsIndexTool authorises the signed-index refresh, the one write the
	// agent serves under the reserved "index" segment.
	agentAppsIndexTool = "appstore.index"
	// agentAppsIndexRefreshPath is that write's exact agent path. "index" is
	// not an app id there, so the two-segment route is spelled out instead of
	// going through the action table.
	agentAppsIndexRefreshPath = agentAppsBase + "/index/refresh"
	// agentAppIndexRefreshTimeout bounds the panel's wait for the synchronous
	// index refresh. The agent may spend up to 2 minutes downloading the index,
	// signature and every manifest; the default 5s BFF budget would turn a
	// healthy refresh into a 504 while the agent is still working.
	agentAppIndexRefreshTimeout = 150 * time.Second
)

// agentAppActionTools is the fixed action vocabulary. The agent validates the
// word again and answers 404 for anything else, but matching it here keeps an
// approval from being minted for a path that is not the documented route.
var agentAppActionTools = map[string]string{
	"install":   agentAppsInstallTool,
	"upgrade":   agentAppsInstallTool,
	"uninstall": agentAppsInstallTool,
	"start":     agentAppsLifecycleTool,
	"stop":      agentAppsLifecycleTool,
	"reload":    agentAppsLifecycleTool,
}

// handleAgentAppWrite proxies POST /v1/apps/{id}/{action}. Node resolution and
// failure mapping are the read proxy's; this adds the exact route table, the
// 4 MiB body bound (the body may be empty) and the approval the agent's route
// expects.
//
// The 202 an action answers with names the queued job only agent-relative
// (Location: /v1/jobs/{id}). That path would 404 on the panel, and §14.3 keeps
// agent redirects behind the BFF, so the panel answers the Location of its own
// job read route, built from the job id the accepted body carries.
func (o Options) handleAgentAppWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, tool, ok := agentAppWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented app lifecycle actions and the index refresh are proxied")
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
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	var timeout time.Duration
	if agentPath == agentAppsIndexRefreshPath {
		timeout = agentAppIndexRefreshTimeout
	}
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Timeout:   timeout,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: tool, Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	writeAgentAppJobLocation(w, r, id, resp)
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentAppWritePath rebuilds the one app POST the agent serves and accepts
// nothing else: /v1/apps/{id}/{action} for the six lifecycle words, or the
// reserved /v1/apps/index/refresh. A trailing slash, an empty segment, a dot
// segment, a deeper path or the collection itself names no write, so it is a
// 405 before an approval exists.
//
// "index/refresh" is matched before the action table because "index" is not an
// app id: the agent answers that path with the refresh whatever the ledger
// holds, and the panel must mint the refresh's tool rather than an app action's.
func agentAppWritePath(r *http.Request) (string, string, bool) {
	if r.Method != http.MethodPost {
		return "", "", false
	}
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	if len(segs) != 2 {
		return "", "", false
	}
	if segs[0] == "index" && segs[1] == "refresh" {
		return agentAppsIndexRefreshPath, agentAppsIndexTool, true
	}
	tool, ok := agentAppActionTools[segs[1]]
	if !ok {
		return "", "", false
	}
	id, ok := agentAppIDSegment(segs[0], r.URL.RawPath != "")
	if !ok {
		return "", "", false
	}
	return agentAppsBase + "/" + id + "/" + segs[1], tool, true
}

// agentAppIDSegment decodes the one path segment naming an app. chi hands back
// the escaped path when the request's RawPath is set (for example %2F or %3A)
// and the decoded path otherwise, so unescaping only in the first case decodes
// exactly once. A decoded slash means the request tried to name two segments,
// and a dot segment would let the agent walk a parent path; both are refused
// before an approval is minted.
func agentAppIDSegment(segment string, escaped bool) (string, bool) {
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

// writeAgentAppJobLocation restates the queued job under the panel's own job
// read route. The accepted body carries the same job id the agent put in its
// Location, so the panel can answer a path its own router serves; a body that
// is not the accepted envelope, or an id outside the job-id alphabet, leaves
// the 202 without a Location instead of pointing at something that cannot be
// followed.
func writeAgentAppJobLocation(w http.ResponseWriter, r *http.Request, nodeID string, resp bff.Response) {
	if resp.Status != http.StatusAccepted {
		return
	}
	jobID := agentAppJobID(resp.Body)
	if !agentAppJobIDOK(jobID) {
		return
	}
	prefix := "/api"
	if chi.URLParam(r, "id") != "" {
		// The write went to an explicit node; the home shape would read the
		// job from whichever node the session picked, not necessarily this one.
		prefix += "/nodes/" + url.PathEscape(nodeID)
	}
	w.Header().Set("Location", prefix+"/v1/jobs/"+jobID)
}

// agentAppJobID reads data.job_id from the agent's accepted-action envelope
// (agentapi.AppAction). A different shape is not a job answer.
func agentAppJobID(body []byte) string {
	var env struct {
		Data struct {
			JobID string `json:"job_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}
	return env.Data.JobID
}

// agentAppJobIDOK keeps the id to the alphabet jobrepo mints ("job_" plus hex),
// so a body cannot inject a path separator or a newline into the Location
// header.
func agentAppJobIDOK(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
