package api

// P9-2: the database program's one write — initializing the admin connection of
// an installed MariaDB/PostgreSQL program.
//
// The reads of /v1/database/programs are the generic agent read proxy with
// "database" in agentReadKinds. This file owns the one mutation, because it must
// mint the destructive approval the agent's route checks (database.program.admin,
// confirm = program id) and it must never turn an unknown program subpath into an
// approval for some other route.
//
// The credential itself is only forwarded: the panel does not store, echo or
// remember the program's admin DSN. It lives in the agent's 0600 secret file, the
// same place the registry's other DSNs live.

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentDatabaseProgramsSegment is the agent collection under the database
	// domain; agentDatabaseProgramAction is the only action word inside it.
	agentDatabaseProgramsSegment      = "programs"
	agentDatabaseProgramActionSegment = "admin-connection"
	// agentDatabaseProgramAdminTool is the destructive tool id the agent's route
	// names for the action. The claims must repeat it verbatim.
	agentDatabaseProgramAdminTool = "database.program.admin"
)

// agentDatabaseProgramAdmin is the route's approval class: storing or replacing
// the credential a server's whole management session depends on.
var agentDatabaseProgramAdmin = agentDatabaseWrite{
	tool: agentDatabaseProgramAdminTool, risk: bff.ApprovalRiskDestructive,
}

// agentDatabaseProgramClaims reports whether the path addresses the program
// subtree at all. A claimed path that is not the one documented shape is this
// table's 405, so it never falls through to the server table and answers a
// different Allow set for the same segments.
func agentDatabaseProgramClaims(r *http.Request) bool {
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	return len(segs) >= 1 && segs[0] == agentDatabaseProgramsSegment
}

// handleAgentDatabaseProgramWrite proxies the action. Node resolution, the
// 4 MiB body bound and the failure mapping are the database write surface's;
// this adds only the exact path and the approval.
func (o Options) handleAgentDatabaseProgramWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDatabaseProgramWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented database program endpoint is proxied")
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

// agentDatabaseProgramWritePath rebuilds the agent route from the panel
// wildcard. The program surface has exactly one mutation:
// POST /programs/{id}/admin-connection. A trailing slash, an empty or dot
// segment, a deeper path or another method names no agent route.
func agentDatabaseProgramWritePath(r *http.Request) (string, agentDatabaseWrite, bool) {
	if r.Method != http.MethodPost {
		return "", agentDatabaseWrite{}, false
	}
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	if len(segs) != 3 || segs[0] != agentDatabaseProgramsSegment ||
		segs[2] != agentDatabaseProgramActionSegment {
		return "", agentDatabaseWrite{}, false
	}
	id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
	if !ok {
		return "", agentDatabaseWrite{}, false
	}
	return agentDatabaseBase + "/" + agentDatabaseProgramsSegment + "/" + id + "/" +
		agentDatabaseProgramActionSegment, agentDatabaseProgramAdmin, true
}
