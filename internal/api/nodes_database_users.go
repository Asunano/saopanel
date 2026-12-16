package api

// P4d-4: the account surface of one registered database server. The reads of
// the same paths (the account list, one account's grants) are the generic agent
// read proxy with "database" in agentReadKinds; this file owns the five
// mutations, because each must mint an approval for the tool the agent's own
// route checks — an account created or dropped, a grant applied or revoked, a
// password changed.
//
// The agent's grammar is
// /v1/database/servers/{id}/users[/{user}[/grants|/password]], so every route
// here is user-scoped and the account always comes from the path. That is what
// makes a destructive call's confirm checkable before the token is spent: the
// agent compares the confirm query or body against the path user
// (api_approval_tools.go, requireDatabaseUserConfirm), so the panel forwards
// both untouched and states nothing about them itself.
//
// The panel requires no If-Match of its own: §9.4 makes the parent server's
// validator the agent's precondition, and the write header whitelist already
// forwards the header untouched, so a 412 or 428 the agent writes reaches the
// browser as written. The 4 MiB body bound is the same one the
// server/database/backup table uses. A path that the agent's account grammar
// does not name is a 405 here, never a forward the agent would have to reject
// with its 404.

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// The three path words of the account surface. grants and password hang off
	// one account, never off the server, because the account's host and name are
	// what the engine statement needs.
	agentDatabaseUsersSegment    = "users"
	agentDatabaseGrantsSegment   = "grants"
	agentDatabasePasswordSegment = "password"
	// root-password is the P9-2 destructive reset of the engine's superuser;
	// it lives in the account subtree because it is the same credential class.
	agentDatabaseRootPasswordSegment = "root-password"

	// The five approval ids the agent's route table names for this surface
	// (§9.4). The claims must repeat them verbatim, so each is spelled once.
	agentDatabaseUserTool        = "database.user"
	agentDatabaseUserDeleteTool  = "database.user.delete"
	agentDatabaseGrantTool       = "database.grant"
	agentDatabaseGrantDeleteTool = "database.grant.delete"
	agentDatabasePasswordTool    = "database.password"
)

// The five routes by tool and class. Creating an account and applying a grant
// add a privilege, which is write; dropping an account, revoking a grant and
// changing a password remove or replace an existing credential, which is
// destructive.
var (
	agentDatabaseAccountCreate = agentDatabaseWrite{
		tool: agentDatabaseUserTool, risk: bff.ApprovalRiskWrite,
	}
	agentDatabaseAccountDrop = agentDatabaseWrite{
		tool: agentDatabaseUserDeleteTool, risk: bff.ApprovalRiskDestructive,
	}
	agentDatabaseAccountGrant = agentDatabaseWrite{
		tool: agentDatabaseGrantTool, risk: bff.ApprovalRiskWrite,
	}
	agentDatabaseAccountRevoke = agentDatabaseWrite{
		tool: agentDatabaseGrantDeleteTool, risk: bff.ApprovalRiskDestructive,
	}
	agentDatabaseAccountPassword = agentDatabaseWrite{
		tool: agentDatabasePasswordTool, risk: bff.ApprovalRiskDestructive,
	}
)

// handleAgentDatabaseMutation splits P4d's two database write tables, which the
// router mounts on the same kind prefix: a path in the account subtree belongs
// to the table above, everything else to the server/database/backup table
// (nodes_database_write.go). Both share the read proxy's node resolution,
// failure mapping and response copying, so this is the only place the split is
// made.
func (o Options) handleAgentDatabaseMutation(w http.ResponseWriter, r *http.Request) {
	switch {
	case agentDatabaseProgramClaims(r):
		// P9-2: the program subtree has one write of its own; its table answers
		// the 405 for every other shape rather than the server table.
		o.handleAgentDatabaseProgramWrite(w, r)
	case agentDatabaseAccountClaims(r):
		o.handleAgentDatabaseUserWrite(w, r)
	default:
		o.handleAgentDatabaseWrite(w, r)
	}
}

// handleAgentDatabaseUserWrite proxies the five account mutations. Node
// resolution and failure mapping are the read proxy's; this adds the exact route
// table, the 4 MiB body bound and the approval the agent's route expects.
//
// The body is buffered on every route, DELETE included: a revoke may carry its
// confirm there, and the approval hash binds exactly those bytes.
func (o Options) handleAgentDatabaseUserWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDatabaseUserWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented database account endpoints are proxied")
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
	o.rememberDatabasePassword(r, body, resp)
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentDatabaseAccountClaims reports whether the request addresses the account
// subtree at all. It is deliberately coarser than the route table: a claimed
// path that is not one of the five shapes is the account table's own 405, so
// the shape never falls through to the server table, which would answer a
// different Allow set for the same segments.
func agentDatabaseAccountClaims(r *http.Request) bool {
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	return len(segs) >= 3 && segs[0] == agentDatabaseServersSegment &&
		(segs[2] == agentDatabaseUsersSegment || segs[2] == agentDatabaseRootPasswordSegment)
}

// agentDatabaseRootPasswordWritePath is the root reset's one shape:
// POST /servers/{id}/root-password. It is split out because the account parser
// is already at the architecture line budget.
func agentDatabaseRootPasswordWritePath(r *http.Request, segs []string) (string, agentDatabaseWrite, bool) {
	if len(segs) != 3 || r.Method != http.MethodPost {
		return "", agentDatabaseWrite{}, false
	}
	serverID, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
	if !ok {
		return "", agentDatabaseWrite{}, false
	}
	return agentDatabaseServers + "/" + serverID + "/" + agentDatabaseRootPasswordSegment,
		agentDatabaseAccountPassword, true
}

// agentDatabaseUserWritePath rebuilds the agent route from the panel wildcard and
// accepts nothing else. The account surface has five shapes: POST on one
// server's account collection, DELETE on one account, POST or DELETE on that
// account's grants, and PUT on its password. A trailing slash, an empty or dot
// segment, a deeper path or any other method names no agent route, so it is a
// 405 before an approval exists.
func agentDatabaseUserWritePath(r *http.Request) (string, agentDatabaseWrite, bool) {
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	for _, seg := range segs {
		if seg == "" {
			return "", agentDatabaseWrite{}, false
		}
	}
	if len(segs) < 3 || segs[0] != agentDatabaseServersSegment {
		return "", agentDatabaseWrite{}, false
	}
	if segs[2] == agentDatabaseRootPasswordSegment {
		return agentDatabaseRootPasswordWritePath(r, segs)
	}
	if segs[2] != agentDatabaseUsersSegment {
		return "", agentDatabaseWrite{}, false
	}
	serverID, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
	if !ok {
		return "", agentDatabaseWrite{}, false
	}
	accounts := agentDatabaseServers + "/" + serverID + "/" + agentDatabaseUsersSegment
	switch {
	case len(segs) == 3 && r.Method == http.MethodPost:
		return accounts, agentDatabaseAccountCreate, true
	case len(segs) == 4 && r.Method == http.MethodDelete:
		user, ok := agentDatabaseID(segs[3], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return accounts + "/" + user, agentDatabaseAccountDrop, true
	case len(segs) == 5 && segs[4] == agentDatabaseGrantsSegment:
		user, ok := agentDatabaseID(segs[3], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		grants := accounts + "/" + user + "/" + agentDatabaseGrantsSegment
		switch r.Method {
		case http.MethodPost:
			return grants, agentDatabaseAccountGrant, true
		case http.MethodDelete:
			return grants, agentDatabaseAccountRevoke, true
		default:
			return "", agentDatabaseWrite{}, false
		}
	case len(segs) == 5 && segs[4] == agentDatabasePasswordSegment &&
		r.Method == http.MethodPut:
		user, ok := agentDatabaseID(segs[3], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return accounts + "/" + user + "/" + agentDatabasePasswordSegment,
			agentDatabaseAccountPassword, true
	default:
		return "", agentDatabaseWrite{}, false
	}
}
