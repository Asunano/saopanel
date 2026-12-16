package agentcore

// P4d-4: the write half of the account surface — create, drop, grant, revoke
// and password. Every route here runs behind runDatabaseWrite, so the method,
// the idempotency key and the approval token are decided before a statement is
// built (api_db_users.go owns that dispatch).
//
// The password is read from the request body once and used once: it is never
// copied into a response, a log line or an error. The three destructive tools
// repeat their target in confirm (§4.7); the handler checks again as well, so a
// node whose approval gate is disabled still refuses a mismatched confirmation.
//
// Arguments are validated between databaseUserServer and databaseUserBackend,
// so a bad request never opens an engine session.

import (
	"net/http"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// handleDatabaseUserCreate answers POST /users with 201 and the created account.
// The password is read from the body once and never copied into the response.
func (s *APIServer) handleDatabaseUserCreate(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, true)
	if !ok {
		return
	}
	var in agentapi.DatabaseUserCreate
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	user, host, err := normalizeDatabaseAccount(srv.Engine, in.User, in.Host)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "create database user", err)
		return
	}
	if protectedDatabaseUser(user) {
		writeAPIError(w, http.StatusForbidden, codeDatabaseUserProtected,
			msgDatabaseUserProtected, rid)
		return
	}
	if err := validateDatabasePassword(in.Password); err != nil {
		s.writeDatabaseUserError(w, rid, "create database user", err)
		return
	}
	if strings.TrimSpace(in.Database) != "" {
		if in.Database, err = normalizeDatabaseSchema(srv.Engine, in.Database); err != nil {
			s.writeDatabaseUserError(w, rid, "create database user", err)
			return
		}
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	in.User, in.Host = user, host
	created, err := backend.CreateUser(r.Context(), in)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "create database user", err)
		return
	}
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true, Data: created, RequestID: rid,
	})
}

// handleDatabaseUserDelete answers DELETE /users/{user}?host=&confirm= with 204.
// The approval gate already compared confirm; the check is repeated here so a
// server with the gate disabled still refuses a mismatched confirmation.
func (s *APIServer) handleDatabaseUserDelete(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, true)
	if !ok {
		return
	}
	account, host, err := normalizeDatabaseAccount(srv.Engine, user, r.URL.Query().Get("host"))
	if err != nil {
		s.writeDatabaseUserError(w, rid, "delete database user", err)
		return
	}
	if protectedDatabaseUser(account) {
		writeAPIError(w, http.StatusForbidden, codeDatabaseUserProtected,
			msgDatabaseUserProtected, rid)
		return
	}
	if strings.TrimSpace(r.URL.Query().Get("confirm")) != account {
		writeConfirmError(w, rid, "confirm_mismatch", "confirm must equal the user name")
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	if err := backend.DeleteUser(r.Context(), account, host); err != nil {
		s.writeDatabaseUserError(w, rid, "delete database user", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDatabaseGrantChange applies (revoke=false) or removes (revoke=true) the
// request's privilege set. A revoke carries "user@database" in confirm, from the
// query or the body; the gate enforced it before the token was spent.
func (s *APIServer) handleDatabaseGrantChange(w http.ResponseWriter, r *http.Request,
	rid, serverID, user string, revoke bool) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, true)
	if !ok {
		return
	}
	var in agentapi.DatabaseGrantChange
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	account, host, err := s.grantAccount(w, rid, srv.Engine, r, in, user)
	if err != nil {
		return
	}
	if protectedDatabaseUser(account) {
		writeAPIError(w, http.StatusForbidden, codeDatabaseUserProtected,
			msgDatabaseUserProtected, rid)
		return
	}
	if revoke && !databaseGrantConfirmMatches(r, in, account) {
		writeConfirmError(w, rid, "confirm_mismatch", `confirm must equal "user@database"`)
		return
	}
	database, table, privileges, err := s.grantScope(w, rid, srv.Engine, in)
	if err != nil {
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	in.User, in.Host, in.Database, in.Table, in.Privileges = account, host, database, table, privileges
	if revoke {
		err = backend.Revoke(r.Context(), in)
	} else {
		err = backend.Grant(r.Context(), in)
	}
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database grant", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// grantAccount validates the account the grant addresses and refuses a body
// user that disagrees with the path. The query's host wins when the body has
// none, so a host-addressed MariaDB account stays addressable.
func (s *APIServer) grantAccount(w http.ResponseWriter, rid string, engine databaserepo.Engine,
	r *http.Request, in agentapi.DatabaseGrantChange, user string) (string, string, error) {
	host := strings.TrimSpace(in.Host)
	if host == "" {
		host = strings.TrimSpace(r.URL.Query().Get("host"))
	}
	account, host, err := normalizeDatabaseAccount(engine, user, host)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database grant", err)
		return "", "", err
	}
	if in.User != "" && strings.TrimSpace(in.User) != account {
		writeDatabaseArgs(w, rid, "the user in the body must equal the user in the path")
		return "", "", errDatabaseArgs
	}
	return account, host, nil
}

// grantScope validates the schema and the closed privilege set.
func (s *APIServer) grantScope(w http.ResponseWriter, rid string, engine databaserepo.Engine,
	in agentapi.DatabaseGrantChange) (string, string, []string, error) {
	database, err := normalizeDatabaseSchema(engine, in.Database)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database grant", err)
		return "", "", nil, err
	}
	table, err := normalizeDatabaseTable(engine, in.Table)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database grant", err)
		return "", "", nil, err
	}
	privileges, err := normalizeGrantPrivileges(in.Privileges)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database grant", err)
		return "", "", nil, err
	}
	return database, table, privileges, nil
}

// databaseGrantConfirmMatches compares confirm with the account and schema the
// body names. Accepting a confirm that does not name both would make the
// destructive check meaningless.
func databaseGrantConfirmMatches(r *http.Request, in agentapi.DatabaseGrantChange, account string) bool {
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	if confirm == "" {
		confirm = strings.TrimSpace(in.Confirm)
	}
	return confirm == account+"@"+strings.TrimSpace(in.Database)
}

// handleDatabaseUserPassword answers PUT /users/{user}/password with 204. The
// body's confirm repeats the path's user; the new password is used once.
func (s *APIServer) handleDatabaseUserPassword(w http.ResponseWriter, r *http.Request, rid, serverID, user string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, true)
	if !ok {
		return
	}
	var in agentapi.DatabasePasswordChange
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	account, host, err := normalizeDatabaseAccount(srv.Engine, user, in.Host)
	if err != nil {
		s.writeDatabaseUserError(w, rid, "change database password", err)
		return
	}
	if protectedDatabaseUser(account) {
		writeAPIError(w, http.StatusForbidden, codeDatabaseUserProtected,
			msgDatabaseUserProtected, rid)
		return
	}
	if strings.TrimSpace(in.Confirm) != account {
		writeConfirmError(w, rid, "confirm_mismatch", "confirm must equal the user name")
		return
	}
	if err := validateDatabasePassword(in.Password); err != nil {
		s.writeDatabaseUserError(w, rid, "change database password", err)
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	if err := backend.SetPassword(r.Context(), account, host, in.Password); err != nil {
		s.writeDatabaseUserError(w, rid, "change database password", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
