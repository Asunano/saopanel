package agentcore

// P4d-2/P4d-3: the database-registry surface (agent-api §9.4, §9.7). This file
// owns the path grammar, the method split and every read; api_database_write.go
// owns the mutations. Rows live in the agent database and move through
// internal/core/databaserepo.
//
// The server and the database row carry the ETags of §7.1 (`"db:<id>:<rv>"` and
// `"dbserver:<id>:<rv>"`); a backup has no version and therefore no ETag.
// database/sql is deliberately absent (lint-arch rule 10): no DSN, password or
// secret file content is read here — the DTO publishes has_secret only.
import (
	"errors"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

const (
	apiPathDatabasePrefix    = "/v1/database/"
	apiPathDatabaseServers   = "/v1/database/servers"
	apiPathDatabaseDatabases = "/v1/database/databases"
	apiPathDatabaseBackups   = "/v1/database/backups"
	apiPathDatabasePrograms  = "/v1/database/programs"

	// codeDatabaseUnavailable is the fail-closed answer of a server without an
	// agent database: the registry is missing, not the row.
	codeDatabaseUnavailable = "database_unavailable"
	// The three not-found codes name the kind the path addressed; the messages
	// are shared with the write half so a read and a write cannot drift apart.
	codeDatabaseServerNotFound = "database_server_not_found"
	codeDatabaseNotFound       = "database_not_found"
	codeDatabaseBackupNotFound = "database_backup_not_found"

	msgDatabaseServerNotFound = "no database server with that id is registered on this node"
	msgDatabaseNotFound       = "no database with that id is registered on this node"
	msgDatabaseBackupNotFound = "no database backup with that id is catalogued on this node"

	databaseRouteServers      = "servers"
	databaseRouteDatabases    = "databases"
	databaseRouteBackups      = "backups"
	databaseRoutePrograms     = "programs"
	databaseRouteRootPassword = "root-password"
	databaseRouteSchema       = "schema"
	// P9-2 M-4: the export and import words and the import staging collection.
	databaseRouteExport  = "export"
	databaseRouteImport  = "import"
	databaseRouteImports = "imports"
)

// newDatabaseRepo wires the registry repository. A nil database means no registry
// at all: every database route then answers 503 database_unavailable rather than
// pretending the node has no servers.
func newDatabaseRepo(db *store.DB, nodeID string, now func() time.Time) *databaserepo.Repo {
	if db == nil {
		return nil
	}
	return databaserepo.New(db.SQL(), nodeID, now)
}

// routeDatabase owns every path under /v1/database/. A malformed path is this
// surface's 404; each helper below splits the read from the P4d-3 mutation, so a
// method a path does not serve is 405 with that path's Allow set, not a 404.
func (s *APIServer) routeDatabase(w http.ResponseWriter, r *http.Request, rid string) bool {
	segs, ok := databasePathSegments(r.URL.Path)
	if !ok {
		return false
	}
	if segs == nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	}
	if s.routeDatabaseTransfer(w, r, rid, segs) {
		return true
	}
	switch {
	case len(segs) >= 1 && len(segs) <= 3 && segs[0] == databaseRoutePrograms:
		// P9-2: the installed-program surface. Two reads and the one explicit
		// admin-connection action; lifecycle stays the app surface.
		s.routeDatabasePrograms(w, r, rid, segs)
	case len(segs) == 1 && segs[0] == databaseRouteServers:
		s.routeDatabaseServers(w, r, rid)
	case len(segs) == 2 && segs[0] == databaseRouteServers:
		s.routeDatabaseServer(w, r, rid, segs[1])
	case len(segs) == 3 && segs[0] == databaseRouteServers && segs[2] == databaseRouteRootPassword:
		s.routeDatabaseRootPassword(w, r, rid, segs[1])
	case len(segs) >= 3 && len(segs) <= 5 && segs[0] == databaseRouteServers && segs[2] == databaseRouteUsers:
		// P4d-4: the account surface. api_db_users.go owns every handler and the
		// method split; this file only forwards the claimed shape.
		s.routeDatabaseUsers(w, r, rid, segs)
	case len(segs) == 3 && segs[0] == databaseRouteServers && segs[2] == databaseRouteDatabases:
		s.routeDatabaseSchemas(w, r, rid, segs[1])
	case len(segs) == 2 && segs[0] == databaseRouteDatabases:
		s.routeDatabaseSchema(w, r, rid, segs[1])
	case len(segs) == 3 && segs[0] == databaseRouteDatabases && segs[2] == databaseRouteBackups:
		s.routeDatabaseBackups(w, r, rid, segs[1])
	case len(segs) == 3 && segs[0] == databaseRouteDatabases && segs[2] == databaseRouteSchema:
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			s.handleDatabaseSchemaGet(w, r, rid, segs[1])
		} else {
			writeMethodNotAllowed(w, rid, http.MethodGet)
		}
	case len(segs) >= 2 && len(segs) <= 3 && segs[0] == databaseRouteBackups:
		// api_database_backup.go owns the item and its download/restore actions.
		s.routeDatabaseBackupPath(w, r, rid, segs[1:])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
	return true
}

// routeDatabaseServers: GET is the read, POST the database.write registration.
func (s *APIServer) routeDatabaseServers(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseServerList(w, r, rid)
	case http.MethodPost:
		s.routeDatabaseWrite(w, r, apiToolDatabaseWrite, http.MethodPost, rid,
			s.handleDatabaseServerCreate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeDatabaseServer: GET the read, PUT the versioned replace, DELETE the
// destructive versioned removal.
func (s *APIServer) routeDatabaseServer(w http.ResponseWriter, r *http.Request, rid, id string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseServerGet(w, r, rid, id)
	case http.MethodPut:
		s.routeDatabaseWrite(w, r, apiToolDatabaseWrite, http.MethodPut, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) { s.handleDatabaseServerUpdate(w, r, rid, id) })
	case http.MethodDelete:
		s.routeDatabaseWrite(w, r, apiToolDatabaseDelete, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) { s.handleDatabaseServerDelete(w, r, rid, id) })
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, PUT, DELETE")
	}
}

// routeDatabaseSchemas: GET the read, POST the database.write create. A create
// adds a row, so it has no If-Match; the unique name key refuses a repeat.
func (s *APIServer) routeDatabaseSchemas(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseList(w, r, rid, serverID)
	case http.MethodPost:
		s.routeDatabaseWrite(w, r, apiToolDatabaseWrite, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) { s.handleDatabaseCreate(w, r, rid, serverID) })
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeDatabaseSchema: GET the read, DELETE the destructive parent-If-Match
// removal.
func (s *APIServer) routeDatabaseSchema(w http.ResponseWriter, r *http.Request, rid, id string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseGet(w, r, rid, id)
	case http.MethodDelete:
		s.routeDatabaseWrite(w, r, apiToolDatabaseDelete, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) { s.handleDatabaseDelete(w, r, rid, id) })
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

// routeDatabaseBackups: GET the read, POST queues one dump under database.backup.
func (s *APIServer) routeDatabaseBackups(w http.ResponseWriter, r *http.Request, rid, databaseID string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseBackupList(w, r, rid, databaseID)
	case http.MethodPost:
		s.routeDatabaseWrite(w, r, apiToolDatabaseBackup, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseBackupCreate(w, r, rid, databaseID)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeDatabaseWrite runs one mutation behind the registry readiness gate: a node
// without an agent database answers 503 before the approval gate is consulted.
func (s *APIServer) routeDatabaseWrite(w http.ResponseWriter, r *http.Request,
	tool, method, rid string, handler apiWriteHandler) {
	if s.databaseReady(w, rid) {
		s.runDatabaseWrite(w, r, tool, method, rid, handler)
	}
}

// databasePathSegments splits what follows /v1/database/; false means the path is
// outside the surface. An empty/dot segment, a trailing slash or more than five
// segments returns nil with true: the path is claimed, so the caller answers
// 404. Five is the deepest route (`servers/{id}/users/{user}/grants`).
func databasePathSegments(p string) ([]string, bool) {
	rest, ok := strings.CutPrefix(p, apiPathDatabasePrefix)
	if !ok {
		return nil, false
	}
	if rest == "" {
		return nil, true
	}
	segs := strings.Split(rest, "/")
	if len(segs) > 5 {
		return nil, true
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return nil, true
		}
	}
	return segs, true
}

// handleDatabaseServerList answers GET /v1/database/servers.
func (s *APIServer) handleDatabaseServerList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.databaseReady(w, rid) {
		return
	}
	rows, err := s.dbrepo.ListServers(r.Context())
	if err != nil {
		s.writeDatabaseReadError(w, rid, "list database servers", "", "", err)
		return
	}
	items := make([]agentapi.DatabaseServer, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiDatabaseServer(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseServerList{Items: items}, RequestID: rid,
	})
}

// handleDatabaseServerGet answers GET /v1/database/servers/{id} with the row's
// ETag and a bodyless 304 on a matching If-None-Match.
func (s *APIServer) handleDatabaseServerGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.databaseReady(w, rid) {
		return
	}
	srv, err := s.dbrepo.GetServer(r.Context(), id)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database server "+id,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	writeDatabaseCached(w, r, rid, srv.ETag(), apiDatabaseServer(srv))
}

// handleDatabaseList answers GET /v1/database/servers/{id}/databases. An unknown
// server is 404 while a known one with no schemas lists as [].
func (s *APIServer) handleDatabaseList(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	if !s.databaseReady(w, rid) {
		return
	}
	if _, err := s.dbrepo.GetServer(r.Context(), serverID); err != nil {
		s.writeDatabaseReadError(w, rid, "get database server "+serverID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	rows, err := s.dbrepo.ListDatabases(r.Context(), serverID)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "list databases of "+serverID, "", "", err)
		return
	}
	items := make([]agentapi.Database, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiDatabase(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseList{Items: items}, RequestID: rid,
	})
}

// handleDatabaseGet answers GET /v1/database/databases/{id}.
func (s *APIServer) handleDatabaseGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.databaseReady(w, rid) {
		return
	}
	row, err := s.dbrepo.GetDatabase(r.Context(), id)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database "+id,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	writeDatabaseCached(w, r, rid, row.ETag(), apiDatabase(row))
}

// handleDatabaseBackupList answers GET /v1/database/databases/{id}/backups; the
// parent schema is resolved first, like the server's child list.
func (s *APIServer) handleDatabaseBackupList(w http.ResponseWriter, r *http.Request, rid, databaseID string) {
	if !s.databaseReady(w, rid) {
		return
	}
	if _, err := s.dbrepo.GetDatabase(r.Context(), databaseID); err != nil {
		s.writeDatabaseReadError(w, rid, "get database "+databaseID,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	rows, err := s.dbrepo.ListBackups(r.Context(), databaseID)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "list backups of "+databaseID, "", "", err)
		return
	}
	items := make([]agentapi.DatabaseBackup, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiDatabaseBackup(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseBackupList{Items: items}, RequestID: rid,
	})
}

// databaseReady is the fail-closed gate for every registry read and write; it runs
// before a not-found answer, so a missing registry never reads as an absent row.
func (s *APIServer) databaseReady(w http.ResponseWriter, rid string) bool {
	if s.dbrepo != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable,
		"the agent database registry is not configured on this node", rid)
	return false
}

// writeDatabaseReadError maps the repository's typed failures: ErrNotFound is the
// caller's 404 with the code it addressed, anything else is internal and its
// detail stays in the agent log (a driver error can name the node database file).
func (s *APIServer) writeDatabaseReadError(w http.ResponseWriter, rid, what, code, msg string, err error) {
	if code != "" && errors.Is(err, databaserepo.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, code, msg, rid)
		return
	}
	s.log.Error("agent api: "+what+" failed", "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read the database registry", rid)
}

// writeDatabaseCached writes one versioned read: ETag, 304 on a match, else body.
func writeDatabaseCached(w http.ResponseWriter, r *http.Request, rid, etag string, data any) {
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// apiDatabaseServer maps a registry row to the wire DTO. HasSecret is the only
// trace of secret_ref: the path is agent-local and is never serialised.
func apiDatabaseServer(row databaserepo.Server) agentapi.DatabaseServer {
	return agentapi.DatabaseServer{
		ID:              row.ID,
		Engine:          string(row.Engine),
		Name:            row.Name,
		Listen:          row.Listen,
		ManagementMode:  string(row.ManagementMode),
		Version:         row.Version,
		ResourceVersion: row.ResourceVersion,
		HasSecret:       strings.TrimSpace(row.SecretRef) != "",
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

// apiDatabase maps a schema row to the wire DTO. ETag is derived once in
// databaserepo so the header and the body cannot disagree.
func apiDatabase(row databaserepo.Database) agentapi.Database {
	return agentapi.Database{
		ID:              row.ID,
		ServerID:        row.ServerID,
		Name:            row.Name,
		Charset:         row.Charset,
		Purpose:         row.Purpose,
		ResourceVersion: row.ResourceVersion,
		ETag:            row.ETag(),
	}
}

// apiDatabaseBackup maps a catalogue row to the wire DTO. State stays a string on
// the wire so a newer agent's state does not break an older client.
func apiDatabaseBackup(row databaserepo.Backup) agentapi.DatabaseBackup {
	return agentapi.DatabaseBackup{
		ID:         row.ID,
		ServerID:   row.ServerID,
		DatabaseID: row.DatabaseID,
		Name:       row.Name,
		Path:       row.Path,
		SizeBytes:  row.SizeBytes,
		SHA256:     row.SHA256,
		State:      string(row.State),
		Scope:      string(row.Scope),
		CreatedAt:  row.CreatedAt,
	}
}
