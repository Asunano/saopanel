package agentcore

import (
	"net/http"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// createEngineSchema runs the engine DDL before the registry row. Without a
// data root (tests) the row-only path is kept; a real agent always has one.
func (s *APIServer) createEngineSchema(w http.ResponseWriter, r *http.Request, rid string,
	srv databaserepo.Server, id, name string) bool {
	if s.dbsecrets == nil {
		return true
	}
	if _, err := s.databaseAdminDSN(srv.ID); err != nil {
		return true // row-only legacy registration without a stored DSN
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return false
	}
	defer backend.Close()
	schema, ok := backend.(databaseSchemaBackend)
	if !ok {
		return true
	}
	if err := schema.CreateSchema(r.Context(), name); err != nil {
		s.writeDatabaseWriteError(w, rid, "create schema "+id,
			codeDatabaseError, "the engine rejected the schema create", err)
		return false
	}
	return true
}

// dropEngineSchema runs DROP DATABASE before deleting the registry row.
func (s *APIServer) dropEngineSchema(w http.ResponseWriter, r *http.Request, rid string,
	row databaserepo.Database) bool {
	if s.dbsecrets == nil {
		return true
	}
	if _, err := s.databaseAdminDSN(row.ServerID); err != nil {
		return true
	}
	srv, err := s.dbrepo.GetServer(r.Context(), row.ServerID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database server "+row.ServerID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return false
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return false
	}
	defer backend.Close()
	schema, ok := backend.(databaseSchemaBackend)
	if !ok {
		return true
	}
	if err := schema.DropSchema(r.Context(), row.Name); err != nil {
		s.writeDatabaseWriteError(w, rid, "drop schema "+row.ID,
			codeDatabaseError, "the engine rejected the schema drop", err)
		return false
	}
	return true
}

// handleDatabaseSchemaGet exposes catalogue metadata only: arbitrary SQL is
// deliberately not a v1 endpoint.
func (s *APIServer) handleDatabaseSchemaGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	row, err := s.dbrepo.GetDatabase(r.Context(), id)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database "+id, codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	srv, err := s.dbrepo.GetServer(r.Context(), row.ServerID)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database server "+row.ServerID, codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	schema, ok := backend.(databaseSchemaBackend)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnsupported, msgDatabaseUnsupported, rid)
		return
	}
	tables, err := schema.Schema(r.Context(), row.Name)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "read schema "+id, codeDatabaseError, "the engine rejected the schema read", err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: agentapi.DatabaseSchema{
		ID: id, Name: row.Name, Engine: string(srv.Engine), Tables: tables,
	}, RequestID: rid})
}
