package agentcore

// P9-2 §3.1.1: the explicit "initialize admin connection" action of one
// installed database program.
//
// The install hook links a program it can verify; a package that protects its
// superuser with a password the agent cannot read leaves the card in
// admin_connection="required". This route is that gap's safe answer: the
// operator supplies the account the engine already has (or a complete DSN), the
// agent proves it with a real login, and only then is the credential stored and
// the row's secret_ref linked. Nothing is faked: a refused login writes no
// secret.
//
// The action repeats the program id in confirm because replacing a working
// admin credential is destructive: a mistyped request must not silently take
// the panel's management session away from a server that had one.

import (
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const (
	// databaseProgramAdminConnectionRoute is the only action word under
	// /v1/database/programs/{id}.
	databaseProgramAdminConnectionRoute = "admin-connection"
	// codeDatabaseProgramNotManaged: the program is linked to a row this
	// surface must not write (adopted/readonly). The card reports it; the
	// advanced server page owns that row's credentials.
	codeDatabaseProgramNotManaged = "database_program_not_managed"
	msgDatabaseProgramNotManaged  = "the program's linked database server is not managed by the app store"
	// codeDatabaseProgramCredentialRefused is the verified-login failure: the
	// shape was acceptable, the engine said no. It never carries the value.
	codeDatabaseProgramCredentialRefused = "database_program_credential_refused"
	msgDatabaseProgramCredentialRefused  = "the engine refused the supplied admin connection; check the user, password and socket/host"
)

// routeDatabaseProgramAction serves POST /v1/database/programs/{id}/admin-connection
// through the database write gate: the request names the destructive
// database.program.admin tool and its confirm is the program id.
func (s *APIServer) routeDatabaseProgramAction(w http.ResponseWriter, r *http.Request, rid, appID string) {
	s.routeDatabaseWrite(w, r, apiToolDatabaseProgramAdmin, http.MethodPost, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDatabaseProgramAdminConnection(w, r, rid, appID)
		})
}

// handleDatabaseProgramAdminConnection answers the action. The order is the
// request's own: the program must exist and be a database program (404), the
// confirmation must name it (422), the credential must log in (422), and only
// then is the row linked and the secret stored.
func (s *APIServer) handleDatabaseProgramAdminConnection(w http.ResponseWriter, r *http.Request, rid, appID string) {
	if !s.appStoreReady(w, rid) || !s.databaseReady(w, rid) {
		return
	}
	rec, err := s.apps.Get(r.Context(), appID)
	if err != nil {
		s.writeDatabaseProgramLookupError(w, rid, appID, "get app "+appID, err)
		return
	}
	programManifest := s.databaseProgramManifests()[appID]
	programManifest.ID = rec.ID
	if strings.TrimSpace(programManifest.Version) == "" {
		programManifest.Version = rec.Version
	}
	engine := databaseProgramEngine(rec.ID, programManifest.Name)
	if engine == "" {
		writeAPIError(w, http.StatusNotFound, codeDatabaseProgramNotFound,
			msgDatabaseProgramNotFound, rid)
		return
	}
	var in agentapi.DatabaseProgramAdminConnection
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	if strings.TrimSpace(in.Confirm) != appID {
		writeConfirmError(w, rid, "confirm_mismatch",
			"initializing the admin connection must repeat the program id in confirm")
		return
	}
	srvEngine := databaserepo.Engine(engine)
	dsn, endpoint, err := dsnForProgramRequest(srvEngine, in)
	if err != nil {
		writeDatabaseArgs(w, rid, err.Error())
		return
	}
	if err := verifyDatabaseAdminDSN(r.Context(), srvEngine, dsn); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeDatabaseProgramCredentialRefused,
			msgDatabaseProgramCredentialRefused, rid)
		return
	}
	s.storeProgramAdminConnection(w, r, rid, appID, programManifest, srvEngine, dsn, endpoint)
}

// storeProgramAdminConnection writes the verified credential and answers. The
// row is linked first (a program with no row gets its managed one here), the
// secret second, so a failure leaves the row and no secret rather than a secret
// nothing points at.
func (s *APIServer) storeProgramAdminConnection(w http.ResponseWriter, r *http.Request,
	rid, appID string, programManifest manifest.Manifest, engine databaserepo.Engine,
	dsn string, endpoint databaseProgramEndpoint) {
	if s.dbsecrets == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseSecretUnavailable,
			msgDatabaseSecretUnavailable, rid)
		return
	}
	row, ok := s.linkProgramRow(w, r, rid, appID, programManifest, endpoint)
	if !ok {
		return
	}
	ref, err := s.dbsecrets.Write(row.ID, dsn)
	if err != nil {
		s.log.Error("agent api: store the program admin credential failed",
			"app", appID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot store the database credential", rid)
		return
	}
	if !s.updateProgramSecret(w, r, rid, row, ref, endpoint) {
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseProgramAdminResult{
			ID: appID, ServerID: row.ID, AdminConnection: "ready", Listen: row.Listen,
		},
		RequestID: rid,
	})
}

// linkProgramRow creates or updates the managed row for the program and refuses
// a row the operator owns. An empty endpoint (a complete DSN was supplied)
// keeps the discovered address when the row already has one.
func (s *APIServer) linkProgramRow(w http.ResponseWriter, r *http.Request, rid, appID string,
	programManifest manifest.Manifest, endpoint databaseProgramEndpoint) (databaserepo.Server, bool) {
	registrar := newDatabaseProgramRegistrar(agentRoot(s.agent.opts),
		s.agent.appPaths.ManifestDir, s.dbrepo, s.dbsecrets, s.log)
	if endpoint.listen() == "" {
		endpoint = registrar.programEndpoint(r.Context(), programManifest,
			databaserepo.Engine(databaseProgramEngine(appID, programManifest.Name)), false)
	}
	row, _, err := registrar.ensureManagedRow(r.Context(), programManifest, endpoint)
	if err != nil {
		s.log.Error("agent api: link the database program row failed", "app", appID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot register the database program", rid)
		return databaserepo.Server{}, false
	}
	if row.ManagementMode != databaserepo.ManagementManaged {
		writeAPIError(w, http.StatusConflict, codeDatabaseProgramNotManaged,
			msgDatabaseProgramNotManaged, rid)
		return databaserepo.Server{}, false
	}
	return row, true
}

// updateProgramSecret points the row at the stored DSN. A failed update removes
// the file this call wrote, so no credential outlives the row it belongs to.
func (s *APIServer) updateProgramSecret(w http.ResponseWriter, r *http.Request, rid string,
	row databaserepo.Server, ref string, endpoint databaseProgramEndpoint) bool {
	hadSecret := strings.TrimSpace(row.SecretRef) != "" && s.dbsecrets.Has(row.ID)
	row.SecretRef = ref
	if listen := endpoint.listen(); listen != "" {
		row.Listen = listen
	}
	if _, err := s.dbrepo.UpdateServer(r.Context(), row); err != nil {
		if !hadSecret {
			s.discardDatabaseSecret(rid, row.ID)
		}
		s.log.Error("agent api: link the program admin credential failed", "server", row.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot link the database credential", rid)
		return false
	}
	return true
}

// writeDatabaseProgramLookupError maps the ledger read: an unknown app is the
// program surface's 404, anything else stays internal.
func (s *APIServer) writeDatabaseProgramLookupError(w http.ResponseWriter, rid, appID, what string, err error) {
	if errors.Is(err, appstorerepo.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, codeDatabaseProgramNotFound,
			msgDatabaseProgramNotFound, rid)
		return
	}
	s.log.Error("agent api: "+what+" failed", "app", appID, "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read the installed app ledger", rid)
}
