package api

// P4a: the host service and process write surface. The read half is the generic
// agent read proxy (nodes_proxy.go) with "services" and "processes" in
// agentReadKinds; this file owns the two mutations, so a service POST or a
// process DELETE can never turn into a buffered read.
//
// The agent checks the approval tool and risk class against its own route, so
// the table here is deliberately path-and-method exact: an unknown path or
// method answers 405 instead of being forwarded for the agent to reject.

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

const (
	// agentServicesBase and agentProcessesBase are the agent collection paths
	// shared by the reads and the two writes.
	agentServicesBase  = "/v1/services"
	agentProcessesBase = "/v1/processes"

	// agentSystemProcessKillTool is the approval id of the kill route. The
	// protocol tool is system.process_kill, but the agent's approval table
	// names the dotted id and compares the claim verbatim (§9.8).
	agentSystemProcessKillTool = "system.process.kill"
)

// systemServiceActions is the fixed lifecycle vocabulary of §9.8. The agent
// validates it again, but matching it here keeps an approval from being minted
// for a path that is not the documented route.
var systemServiceActions = map[string]bool{
	protocol.SystemServiceStart:   true,
	protocol.SystemServiceStop:    true,
	protocol.SystemServiceRestart: true,
	protocol.SystemServiceReload:  true,
	protocol.SystemServiceEnable:  true,
	protocol.SystemServiceDisable: true,
}

// agentSystemWrite is one allowed mutation: the tool the signed approval names
// and the risk class the agent checks it against.
type agentSystemWrite struct{ tool, risk string }

// handleAgentServiceWrite proxies POST /v1/services/{unit}/{action}. The body
// is the optional confirm object the agent's handler decodes; it is forwarded
// byte for byte because the approval hash binds exactly those bytes.
func (o Options) handleAgentServiceWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentServiceActionPath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented service action endpoint is proxied")
		return
	}
	id, addr, ok := o.resolveAgentSystemWrite(w, r)
	if !ok {
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	o.proxyAgentSystemWrite(w, r, id, addr, agentPath, route, body)
}

// handleAgentProcessKill proxies DELETE /v1/processes/{pid}?confirm=. The kill
// has no body: its typed confirmation travels in the query, which the approval
// hash covers through the request target.
func (o Options) handleAgentProcessKill(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentProcessKillPath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented process kill endpoint is proxied")
		return
	}
	id, addr, ok := o.resolveAgentSystemWrite(w, r)
	if !ok {
		return
	}
	o.proxyAgentSystemWrite(w, r, id, addr, agentPath, route, nil)
}

// resolveAgentSystemWrite is the shared node resolution of both mutations. It
// writes the panel error itself, so a caller only branches on ok.
func (o Options) resolveAgentSystemWrite(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return "", "", false
	}
	return id, addr, true
}

// proxyAgentSystemWrite sends one approved mutation to the agent and copies its
// answer. Only the write header whitelist crosses; the browser's cookie,
// origin and X-Approval-Token are dropped by forwardAgentHeaders.
func (o Options) proxyAgentSystemWrite(w http.ResponseWriter, r *http.Request, id, addr, agentPath string, route agentSystemWrite, body []byte) {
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

// agentServiceActionPath rebuilds POST /v1/services/{unit}/{action}. Only that
// exact two-segment shape with a documented action is a write: the read detail
// path, the collection and a deeper or dotted path are not.
func agentServiceActionPath(r *http.Request) (string, agentSystemWrite, bool) {
	if r.Method != http.MethodPost {
		return "", agentSystemWrite{}, false
	}
	segs, ok := agentSystemPathSegments(chi.URLParam(r, "*"))
	if !ok || len(segs) != 2 || !systemServiceActions[segs[1]] {
		return "", agentSystemWrite{}, false
	}
	return agentServicesBase + "/" + strings.Join(segs, "/"),
		agentSystemWrite{protocol.SystemServiceTool, bff.ApprovalRiskWrite}, true
}

// agentProcessKillPath rebuilds DELETE /v1/processes/{pid}. The PID is one
// non-empty, non-dot segment; the agent rejects a non-numeric or mismatched
// confirm after the token is verified.
func agentProcessKillPath(r *http.Request) (string, agentSystemWrite, bool) {
	if r.Method != http.MethodDelete {
		return "", agentSystemWrite{}, false
	}
	segs, ok := agentSystemPathSegments(chi.URLParam(r, "*"))
	if !ok || len(segs) != 1 {
		return "", agentSystemWrite{}, false
	}
	return agentProcessesBase + "/" + segs[0],
		agentSystemWrite{agentSystemProcessKillTool, bff.ApprovalRiskDestructive}, true
}

// agentSystemPathSegments splits a wildcard into segments and rejects an empty
// collection, a trailing slash, an empty segment and a dot entry. It is the one
// guard both write shapes share, so no mutation can address a parent path.
func agentSystemPathSegments(rest string) ([]string, bool) {
	if rest == "" {
		return nil, false
	}
	segs := strings.Split(rest, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return nil, false
		}
	}
	return segs, true
}
