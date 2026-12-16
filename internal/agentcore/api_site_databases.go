package agentcore

// P4d-6: the site-database binding surface — GET/POST
// /v1/sites/{id}/databases and DELETE /v1/sites/{id}/databases/{database_id}.
//
// A binding is a link between a site and a database row; it is not ownership of
// either. Rows live in sp_site_databases and move through
// internal/core/siterepo, so this file owns only the path grammar, the method
// split and the error mapping. The database row is resolved through
// internal/core/databaserepo first: the node schema has no foreign key on the
// link, so the caller is the one place that can refuse a binding to a database
// that does not exist (P4d-6 acceptance: a cross-store id is 404).
//
// database/sql is deliberately absent (lint-arch rule 10): the handlers use the
// two repositories, never the SQL handle, and no DTO carries a DSN or secret.
//
// The POST is sites.database (risk=write) and the DELETE is
// sites.database.delete (risk=destructive, confirm=database_id). Both run
// through runWrite, so the method gate, idempotency and the approval token are
// the same as every other site write. The binding has no resource_version of
// its own; the parent site is the lifecycle owner (agent-data-ownership §2.8).

import (
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

const (
	// codeSiteDatabaseNotFound is the answer to a DELETE for a binding that is
	// not there. It is distinct from site_not_found: the site was resolved, the
	// link was not.
	codeSiteDatabaseNotFound = "database_binding_not_found"

	msgSiteDatabaseNotFound = "this database is not bound to the site"
	msgSiteDatabaseConflict = "this database is already bound to the site"
)

// init registers the two tool methods the site binding routes serve. The table
// belongs to the write pipeline (api_idem.go); the site surface registers its
// own tools, exactly as api_sites_write.go does for sites.create and friends.
func init() {
	writeToolMethod[apiToolSitesDatabase] = http.MethodPost
	writeToolMethod[apiToolSitesDatabaseDelete] = http.MethodDelete
}

// siteDatabaseRepo builds the binding repository for one request. The node id
// is the agent's, never the caller's (agent-data-ownership §2.8).
func (s *APIServer) siteDatabaseRepo() *siterepo.Repo {
	return siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
}

// routeSiteDatabases splits /v1/sites/{id}/databases: GET is the read, POST the
// bind. The readiness gate runs before runWrite, so a node without its agent
// database answers 503 sites_unavailable rather than failing inside the
// approval or idempotency layer.
func (s *APIServer) routeSiteDatabases(w http.ResponseWriter, r *http.Request, id, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteDatabaseList(w, r, id, rid)
	case http.MethodPost:
		if !s.siteStoreReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesDatabase, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteDatabaseBind(w, r, id, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeSiteDatabaseItem owns /v1/sites/{id}/databases/{database_id}. Only
// DELETE is served: a binding has no update and no single-resource read — the
// list is the read, and an edit is an unbind plus a bind.
func (s *APIServer) routeSiteDatabaseItem(w http.ResponseWriter, r *http.Request,
	id, databaseID, rid string) {
	switch r.Method {
	case http.MethodDelete:
		if !s.siteStoreReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesDatabaseDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteDatabaseUnbind(w, r, id, databaseID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "DELETE")
	}
}

// handleSiteDatabaseList answers GET /v1/sites/{id}/databases. An unknown site
// is 404 site_not_found, while a known site with no bindings lists as [].
func (s *APIServer) handleSiteDatabaseList(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	rows, err := s.siteDatabaseRepo().ListSiteDatabases(r.Context(), id)
	if err != nil {
		s.writeSiteDatabaseError(w, rid, "list site databases", "", "", err)
		return
	}
	items := make([]agentapi.SiteDatabase, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiSiteDatabase(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteDatabaseList{Items: items}, RequestID: rid,
	})
}

// handleSiteDatabaseBind answers POST /v1/sites/{id}/databases with 201, the
// stored binding and its Location. The parent site is resolved first, then the
// database row, then the insert: a duplicate is 409, an unknown database 404.
func (s *APIServer) handleSiteDatabaseBind(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	var in agentapi.SiteDatabaseBind
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	databaseID := strings.TrimSpace(in.DatabaseID)
	serverID := strings.TrimSpace(in.ServerID)
	switch {
	case databaseID == "":
		writeAPIFieldError(w, rid, "database_id", "database_id is required")
		return
	case serverID == "":
		writeAPIFieldError(w, rid, "server_id", "server_id is required")
		return
	}
	if !s.requireBindableDatabase(w, r, rid, databaseID) {
		return
	}
	repo := s.siteDatabaseRepo()
	if err := repo.BindSiteDatabase(r.Context(), id, databaseID, serverID, in.Purpose); err != nil {
		s.writeSiteDatabaseError(w, rid, "bind database to site",
			"site_not_found", "no site with that id exists on this node", err)
		return
	}
	row, err := repo.GetSiteDatabase(r.Context(), id, databaseID)
	if err != nil {
		s.writeSiteDatabaseError(w, rid, "read bound database", "", "", err)
		return
	}
	w.Header().Set("Location", apiPathSites+"/"+id+"/"+siteRouteDatabases+"/"+row.DatabaseID)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true, Data: apiSiteDatabase(row), RequestID: rid,
	})
}

// handleSiteDatabaseUnbind answers DELETE /v1/sites/{id}/databases/{database_id}
// with 204. The site is resolved first, so a deleted site is 404
// site_not_found rather than "the binding is gone because its parent is".
func (s *APIServer) handleSiteDatabaseUnbind(w http.ResponseWriter, r *http.Request,
	id, databaseID, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	databaseID = strings.TrimSpace(databaseID)
	if err := s.siteDatabaseRepo().UnbindSiteDatabase(r.Context(), id, databaseID); err != nil {
		s.writeSiteDatabaseError(w, rid, "unbind database from site",
			codeSiteDatabaseNotFound, msgSiteDatabaseNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireBindableDatabase is the caller-side validator the schema cannot
// express. It answers 404 database_not_found for an unknown row and 503 only
// when the registry itself is missing, never pretending the database is gone.
func (s *APIServer) requireBindableDatabase(w http.ResponseWriter, r *http.Request, rid, databaseID string) bool {
	if s.dbrepo == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable,
			"the agent database registry is not configured on this node", rid)
		return false
	}
	if _, err := s.dbrepo.GetDatabase(r.Context(), databaseID); err != nil {
		if errors.Is(err, databaserepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, codeDatabaseNotFound, msgDatabaseNotFound, rid)
			return false
		}
		s.log.Error("agent api: resolve binding database "+databaseID+" failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the database registry", rid)
		return false
	}
	return true
}

// writeSiteDatabaseError maps the binding repository's typed failures. code/msg
// are the 404 the caller addressed (empty means this failure has no 404);
// anything else is internal and its detail stays in the agent log.
func (s *APIServer) writeSiteDatabaseError(w http.ResponseWriter, rid, what, code, msg string, err error) {
	switch {
	case code != "" && errors.Is(err, siterepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, code, msg, rid)
	case errors.Is(err, siterepo.ErrExists):
		writeAPIError(w, http.StatusConflict, codeAlreadyExists, msgSiteDatabaseConflict, rid)
	case strings.Contains(err.Error(), "siterepo: "):
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			siteDatabaseArgsMessage(err), rid)
	default:
		s.log.Error("agent api: "+what+" failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot write the site database bindings", rid)
	}
}

// siteDatabaseArgsMessage keeps the repository's validation text, without the
// package prefix and bounded to a reply-sized line.
func siteDatabaseArgsMessage(err error) string {
	msg := strings.TrimPrefix(err.Error(), "siterepo: ")
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// apiSiteDatabase maps one binding row to the wire DTO. ServerID is the copy
// stored at bind time; the database row is still the authority on the server.
func apiSiteDatabase(row siterepo.SiteDatabase) agentapi.SiteDatabase {
	return agentapi.SiteDatabase{
		SiteID:     row.SiteID,
		DatabaseID: row.DatabaseID,
		ServerID:   row.ServerID,
		Purpose:    row.Purpose,
		CreatedAt:  row.CreatedAt,
	}
}
