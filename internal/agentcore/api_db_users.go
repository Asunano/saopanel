package agentcore

// P4d-4: the account, grant and password routes of one registered server
// (agent-api §9.4). Accounts are engine objects, so every call opens the
// server's stored admin session through databaseUsersBackend; no user row is
// written to the node database and no sp_database_users table exists.
//
// The method split is here, not in api_database.go: that file's routeDatabase
// only forwards the three- to five-segment user paths to routeDatabaseUsers.
// Reads need no approval; the three writes name one tool each and enter
// runDatabaseWrite, so a token is verified before any SQL runs.
//
// database/sql stays absent (rule 10): db_users.go owns it. The admin DSN is
// read from databaseSecrets and never enters a response, a log line or an
// error message.

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const (
	// The three path words under /servers/{id}/users.
	databaseRouteUsers    = "users"
	databaseRouteGrants   = "grants"
	databaseRoutePassword = "password"

	// Stable answer codes (§5.4) of this surface.
	codeDatabaseUnsupported     = "database_unsupported"
	codeDatabaseReadOnly        = "database_readonly"
	codeDatabaseUserNotFound    = "database_user_not_found"
	codeDatabaseUserExists      = "database_user_exists"
	codeDatabaseUserProtected   = "database_user_protected"
	codeDatabaseError           = "database_error"
	msgDatabaseUnsupported      = "SQLite has no users, grants or passwords to manage"
	msgDatabaseReadOnly         = "this server is registered as readonly; the agent never writes to it"
	msgDatabaseUserNotFound     = "no such account exists on this server"
	msgDatabaseUserExists       = "an account with that user and host already exists"
	msgDatabaseUserProtected    = "the server's own accounts cannot be created, changed or dropped"
	msgDatabaseAdminUnavailable = "this server has no stored admin DSN, so accounts cannot be managed"
)

// databaseUserBackendFunc builds the session for one server. It is the seam
// tests replace; production resolves the DSN through databaseSecrets.
type databaseUserBackendFunc func(databaserepo.Server) (databaseUserBackend, error)

// databaseUserBackendSeam holds the test override behind a mutex, so a package
// level replacement is race-free even when tests run in parallel.
var databaseUserBackendSeam struct {
	mu sync.Mutex
	fn databaseUserBackendFunc
}

func databaseUserBackendOverride() databaseUserBackendFunc {
	databaseUserBackendSeam.mu.Lock()
	defer databaseUserBackendSeam.mu.Unlock()
	return databaseUserBackendSeam.fn
}

// setDatabaseUserBackend replaces the backend builder and returns the restore
// function. Tests only; production never calls it.
func setDatabaseUserBackend(fn databaseUserBackendFunc) func() {
	databaseUserBackendSeam.mu.Lock()
	previous := databaseUserBackendSeam.fn
	databaseUserBackendSeam.fn = fn
	databaseUserBackendSeam.mu.Unlock()
	return func() {
		databaseUserBackendSeam.mu.Lock()
		databaseUserBackendSeam.fn = previous
		databaseUserBackendSeam.mu.Unlock()
	}
}

// routeDatabaseUsers dispatches segs[2] == "users" for the three- to
// five-segment shapes; the collection and its item/action children differ only
// in which methods they serve, so a method a shape does not have is a 405.
func (s *APIServer) routeDatabaseUsers(w http.ResponseWriter, r *http.Request, rid string, segs []string) {
	serverID := segs[1]
	switch {
	case len(segs) == 3:
		s.routeDatabaseUserCollection(w, r, rid, serverID)
	case len(segs) == 4:
		s.routeDatabaseUserItem(w, r, rid, serverID, segs[3])
	case len(segs) == 5 && segs[4] == databaseRouteGrants:
		s.routeDatabaseUserGrants(w, r, rid, serverID, segs[3])
	case len(segs) == 5 && segs[4] == databaseRoutePassword:
		s.routeDatabaseUserPassword(w, r, rid, serverID, segs[3])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeDatabaseUserCollection: GET lists, POST creates under database.user.
func (s *APIServer) routeDatabaseUserCollection(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseUserList(w, r, rid, serverID)
	case http.MethodPost:
		s.routeDatabaseWrite(w, r, apiToolDatabaseUser, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseUserCreate(w, r, rid, serverID)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeDatabaseUserItem serves DELETE /users/{user} under database.user.delete.
func (s *APIServer) routeDatabaseUserItem(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	switch r.Method {
	case http.MethodDelete:
		s.routeDatabaseWrite(w, r, apiToolDatabaseUserDelete, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseUserDelete(w, r, rid, serverID, user)
			})
	default:
		writeMethodNotAllowed(w, rid, "DELETE")
	}
}

// routeDatabaseUserGrants: GET lists, POST grants under database.grant, DELETE
// revokes under database.grant.delete.
func (s *APIServer) routeDatabaseUserGrants(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseUserGrants(w, r, rid, serverID, user)
	case http.MethodPost:
		s.routeDatabaseWrite(w, r, apiToolDatabaseGrant, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseGrantChange(w, r, rid, serverID, user, false)
			})
	case http.MethodDelete:
		s.routeDatabaseWrite(w, r, apiToolDatabaseGrantDelete, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseGrantChange(w, r, rid, serverID, user, true)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST, DELETE")
	}
}

// routeDatabaseUserPassword serves PUT /users/{user}/password under
// database.password, a destructive tool (§9.4).
func (s *APIServer) routeDatabaseUserPassword(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	switch r.Method {
	case http.MethodPut:
		s.routeDatabaseWrite(w, r, apiToolDatabasePassword, http.MethodPut, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseUserPassword(w, r, rid, serverID, user)
			})
	default:
		writeMethodNotAllowed(w, rid, "PUT")
	}
}

// databaseUserServer resolves the server and refuses an engine that has no
// users. write also refuses a readonly registration before any connection is
// opened; a read is safe there (§9.4). Handlers validate their arguments between
// this call and databaseUserBackend, so a bad request never reaches the engine.
func (s *APIServer) databaseUserServer(w http.ResponseWriter, r *http.Request,
	rid, serverID string, write bool) (databaserepo.Server, bool) {
	if !s.databaseReady(w, rid) {
		return databaserepo.Server{}, false
	}
	srv, err := s.dbrepo.GetServer(r.Context(), serverID)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database server "+serverID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return databaserepo.Server{}, false
	}
	if srv.Engine == databaserepo.EngineSQLite {
		writeAPIError(w, http.StatusUnprocessableEntity, codeDatabaseUnsupported,
			msgDatabaseUnsupported, rid)
		return databaserepo.Server{}, false
	}
	if write && srv.ManagementMode == databaserepo.ManagementReadonly {
		writeAPIError(w, http.StatusForbidden, codeDatabaseReadOnly, msgDatabaseReadOnly, rid)
		return databaserepo.Server{}, false
	}
	return srv, true
}

// databaseUserBackend opens the admin session; a failure is 503 (or 422 for an
// engine this surface does not serve) and never quotes the DSN.
func (s *APIServer) databaseUserBackend(w http.ResponseWriter, rid string,
	srv databaserepo.Server) (databaseUserBackend, bool) {
	backend, err := s.databaseUsersBackend(srv)
	if err != nil {
		if errors.Is(err, errDatabaseUnsupported) {
			writeAPIError(w, http.StatusUnprocessableEntity, codeDatabaseUnsupported,
				msgDatabaseUnsupported, rid)
			return nil, false
		}
		s.log.Error("agent api: open the database user session", "server", srv.ID, "err", err)
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable,
			msgDatabaseAdminUnavailable, rid)
		return nil, false
	}
	return backend, true
}

// databaseUsersBackend builds the session from the server's stored DSN. The
// test seam replaces the whole resolution, so a fake needs no secret file.
func (s *APIServer) databaseUsersBackend(srv databaserepo.Server) (databaseUserBackend, error) {
	if fn := databaseUserBackendOverride(); fn != nil {
		return fn(srv)
	}
	dsn, err := s.databaseAdminDSN(srv.ID)
	if err != nil {
		return nil, err
	}
	return openDatabaseUserBackend(srv.Engine, dsn)
}

// databaseAdminDSN reads one stored DSN. The reference is resolved by
// databaseSecrets, so the caller cannot choose a path; the value is never
// logged or echoed.
func (s *APIServer) databaseAdminDSN(serverID string) (string, error) {
	if s.dbsecrets == nil {
		return "", errors.New("dbusers: the agent data root is not configured")
	}
	if err := validateDatabaseSecretID(serverID); err != nil {
		return "", errors.New("dbusers: the server id is not a safe secret name")
	}
	raw, err := os.ReadFile(s.dbsecrets.path(serverID))
	if err != nil {
		return "", errors.New("dbusers: the server has no readable admin DSN")
	}
	dsn := strings.TrimSpace(string(raw))
	if dsn == "" {
		return "", errors.New("dbusers: the stored admin DSN is empty")
	}
	return dsn, nil
}

// handleDatabaseUserList answers GET /servers/{id}/users?database=. The query's
// database is validated when present and otherwise unused: both engines list
// accounts server-wide.
func (s *APIServer) handleDatabaseUserList(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, false)
	if !ok {
		return
	}
	database, ok := s.databaseUserQuerySchema(w, rid, r, srv.Engine)
	if !ok {
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	items, err := backend.ListUsers(r.Context(), database)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "list database users", err)
		return
	}
	if items == nil {
		items = []agentapi.DatabaseUser{}
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseUserList{Items: items}, RequestID: rid,
	})
}

// handleDatabaseUserGrants answers GET /users/{user}/grants?database=&host=.
// database is optional on MariaDB and ignored by the simplified PostgreSQL
// view; host addresses the MariaDB account and defaults to "%".
func (s *APIServer) handleDatabaseUserGrants(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, false)
	if !ok {
		return
	}
	database, ok := s.databaseUserQuerySchema(w, rid, r, srv.Engine)
	if !ok {
		return
	}
	account, host, err := normalizeDatabaseAccount(srv.Engine, user, r.URL.Query().Get("host"))
	if err != nil {
		s.writeDatabaseUserError(w, rid, "read database grants", err)
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	items, err := backend.UserGrants(r.Context(), account, host, database)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "read database grants", err)
		return
	}
	if items == nil {
		items = []string{}
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseGrantList{Items: items}, RequestID: rid,
	})
}

// databaseUserQuerySchema validates the optional database query parameter.
func (s *APIServer) databaseUserQuerySchema(w http.ResponseWriter, rid string,
	r *http.Request, engine databaserepo.Engine) (string, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("database"))
	if raw == "" {
		return "", true
	}
	database, err := normalizeDatabaseSchema(engine, raw)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "validate database", err)
		return "", false
	}
	return database, true
}

// writeDatabaseUserError maps the SQL half's typed failures onto stable codes.
// A validation message is the agent's own fixed text; a driver error is logged
// and replaced with a generic message, so a DSN or statement cannot leak.
func (s *APIServer) writeDatabaseUserError(w http.ResponseWriter, rid, what string, err error) {
	switch {
	case errors.Is(err, errDatabaseUnsupported):
		writeAPIError(w, http.StatusUnprocessableEntity, codeDatabaseUnsupported,
			msgDatabaseUnsupported, rid)
	case errors.Is(err, errDatabaseArgs):
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			databaseUserArgsMessage(err), rid)
	case errors.Is(err, errDatabaseUserNotFound):
		writeAPIError(w, http.StatusNotFound, codeDatabaseUserNotFound, msgDatabaseUserNotFound, rid)
	case errors.Is(err, errDatabaseUserExists):
		writeAPIError(w, http.StatusConflict, codeDatabaseUserExists, msgDatabaseUserExists, rid)
	default:
		s.log.Error("agent api: "+what+" failed", "err", err)
		writeAPIError(w, http.StatusBadGateway, codeDatabaseError,
			"the database engine rejected the request", rid)
	}
}

// databaseUserArgsMessage strips the sentinel prefix and bounds the fixed text.
func databaseUserArgsMessage(err error) string {
	msg := strings.TrimPrefix(err.Error(), "dbusers: invalid argument: ")
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}
