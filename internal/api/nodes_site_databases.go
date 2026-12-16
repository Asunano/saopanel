package api

// P4d BFF: the write half of the site-database binding surface. The reads are
// the generic agent read proxy (nodes_proxy.go) with "sites" in agentReadKinds,
// so GET /v1/sites/{id}/databases keeps the agent's ETag and body. This file
// owns the two mutations, so a bind or an unbind can never turn into a buffered
// read or mint an approval for a path the agent does not serve.
//
// The agent checks the approval tool against its own route, so the shapes here
// are exact: POST /v1/sites/{id}/databases is sites.database (risk=write) and
// DELETE /v1/sites/{id}/databases/{database_id} is sites.database.delete
// (risk=destructive, confirm=database_id). Everything else under the binding
// collection is a 405, never a forward for the agent to reject.
//
// The POST body travels byte for byte, and a DELETE's confirm travels in the
// query: the agent compares it with the database id from the path. The panel
// forwards both untouched instead of restating the comparison here.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentSiteDatabasesSegment is the binding collection under one site.
	agentSiteDatabasesSegment = "databases"
	// The approval ids the agent's route table names. The claims must repeat
	// them verbatim, so each is spelled once here.
	agentSiteDatabaseTool       = "sites.database"
	agentSiteDatabaseDeleteTool = "sites.database.delete"
)

// agentSiteDatabaseWrite is one allowed binding mutation: the agent path it
// becomes, the ids it names and the approval the agent checks it against.
type agentSiteDatabaseWrite struct {
	path       string
	siteID     string
	databaseID string
	tool       string
	risk       string
}

// agentSiteDatabaseWritePath rebuilds POST /v1/sites/{id}/databases and
// DELETE /v1/sites/{id}/databases/{database_id}, and accepts nothing else. A
// trailing slash, an empty or dot segment, a deeper path or any other method
// names no binding route, so it is a 405 before an approval exists.
func agentSiteDatabaseWritePath(r *http.Request) (agentSiteDatabaseWrite, bool) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		return agentSiteDatabaseWrite{}, false
	}
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	escaped := r.URL.RawPath != ""
	if len(segs) == 2 && segs[1] == agentSiteDatabasesSegment &&
		r.Method == http.MethodPost {
		return agentSiteDatabaseBindPath(segs[0], escaped)
	}
	if len(segs) == 3 && segs[1] == agentSiteDatabasesSegment &&
		r.Method == http.MethodDelete {
		return agentSiteDatabaseDeletePath(segs[0], segs[2], escaped)
	}
	return agentSiteDatabaseWrite{}, false
}

// agentSiteDatabaseBindPath owns the collection POST. The site id is one
// segment and "trash" stays reserved for the trash routes, exactly as every
// other site write treats it.
func agentSiteDatabaseBindPath(siteSegment string, escaped bool) (agentSiteDatabaseWrite, bool) {
	siteID, ok := agentSiteDatabaseSiteID(siteSegment, escaped)
	if !ok {
		return agentSiteDatabaseWrite{}, false
	}
	return agentSiteDatabaseWrite{
		path:   agentSitesBase + "/" + siteID + "/" + agentSiteDatabasesSegment,
		siteID: siteID,
		tool:   agentSiteDatabaseTool,
		risk:   bff.ApprovalRiskWrite,
	}, true
}

// agentSiteDatabaseDeletePath owns the item DELETE. The database id is one
// segment too; it may contain ":" (the agent's own id alphabet), while a
// decoded "/" or a dot segment is refused before the path is built.
func agentSiteDatabaseDeletePath(siteSegment, databaseSegment string,
	escaped bool) (agentSiteDatabaseWrite, bool) {
	siteID, ok := agentSiteDatabaseSiteID(siteSegment, escaped)
	if !ok {
		return agentSiteDatabaseWrite{}, false
	}
	databaseID, ok := agentDatabaseID(databaseSegment, escaped)
	if !ok {
		return agentSiteDatabaseWrite{}, false
	}
	return agentSiteDatabaseWrite{
		path:       agentSitesBase + "/" + siteID + "/" + agentSiteDatabasesSegment + "/" + databaseID,
		siteID:     siteID,
		databaseID: databaseID,
		tool:       agentSiteDatabaseDeleteTool,
		risk:       bff.ApprovalRiskDestructive,
	}, true
}

// agentSiteDatabaseSiteID decodes the one segment naming a site. It uses the
// same one-segment rule as the database id and keeps "trash" out of the site
// position, because the agent matches the trash collection before a site id.
func agentSiteDatabaseSiteID(segment string, escaped bool) (string, bool) {
	id, ok := agentDatabaseID(segment, escaped)
	return id, ok && id != agentSiteTrashSegment
}

// handleAgentSiteDatabaseWrite proxies one binding mutation. Its only entry is
// handleAgentSiteWrite, which applies the administrator gate before dispatching
// here; this helper must not be mounted as a route on its own. Node resolution
// and failure mapping are the read proxy's; this adds the exact route, the
// 4 MiB body bound and the approval the agent's route expects.
//
// The body is buffered even for DELETE, because the approval hash binds exactly
// the bytes on the wire; a DELETE normally carries only its query confirm.
func (o Options) handleAgentSiteDatabaseWrite(w http.ResponseWriter, r *http.Request,
	route agentSiteDatabaseWrite) {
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
		Path:      route.path,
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
	// The agent's 201 names the new binding as an agent-relative path, which
	// the panel router does not serve. Restate it under the panel address the
	// caller used. A body that does not name a database leaves no Location.
	writeAgentSiteDatabaseLocation(w, r, id, route, resp)
	o.writeAgentReadResponse(w, r, id, resp)
}

// writeAgentSiteDatabaseLocation restates the agent's 201 Location under the
// panel's own site route. The database id comes from the stored row in the
// response body, not from the request: only the agent knows which row it wrote.
func writeAgentSiteDatabaseLocation(w http.ResponseWriter, r *http.Request, nodeID string,
	route agentSiteDatabaseWrite, resp bff.Response) {
	if resp.Status != http.StatusCreated || route.databaseID != "" {
		return
	}
	databaseID := agentSiteDatabaseBoundID(resp.Body)
	if !agentSiteDatabasePathID(databaseID) {
		return
	}
	prefix := "/api"
	if chi.URLParam(r, "id") != "" {
		// The write went to an explicit node; the home shape would read the
		// collection from whichever node the session picked.
		prefix += "/nodes/" + url.PathEscape(nodeID)
	}
	w.Header().Set("Location", prefix+"/v1/sites/"+url.PathEscape(route.siteID)+
		"/"+agentSiteDatabasesSegment+"/"+url.PathEscape(databaseID))
}

// agentSiteDatabaseBoundID reads data.database_id from the agent's binding
// envelope. A different shape is not a binding answer.
func agentSiteDatabaseBoundID(body []byte) string {
	var env struct {
		Data struct {
			DatabaseID string `json:"database_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}
	return env.Data.DatabaseID
}

// agentSiteDatabasePathID keeps the id to one safe path segment before it is
// written into a Location header. The agent's id alphabet is wider than this,
// but a separator, a dot segment or a control byte would build a different
// path, so the panel omits Location instead of pointing somewhere else.
func agentSiteDatabasePathID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c < 0x20 || c == 0x7f || strings.ContainsRune(`/\?#`, c) {
			return false
		}
	}
	return true
}
