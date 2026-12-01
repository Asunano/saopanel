// Package database manages database servers and their catalogs.
//
// The server-first path discovers the MariaDB/PostgreSQL packages the app store
// installed, registers them as managed servers, and lets a signed-in
// administrator create databases directly. The older source registry remains
// for explicitly adopted read-only databases and its schema/query endpoints:
// SQLite is opened mode=ro with PRAGMA query_only; MySQL and Postgres use a
// read-only session/transaction with a statement timeout. The query layer also
// rejects obvious write statements as defense in depth.
package database

import (
	"context"
	"net/http"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "database"

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "数据库", Icon: "database", Order: 130, Group: "站点"}
}

func (*Module) Depends() []string { return nil }

func (*Module) Register(*registry.Registry) error { return nil }

func (*Module) Stop(context.Context) error { return nil }

func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path: "/database", Title: "数据库", Kind: registry.RouteBuiltin, Component: "database",
	}}
}

// HTTP serves the module under /api/database/. The registry strips the mount
// prefix, so these patterns are relative to it.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	m.registerServerRoutes(mux)
	m.registerLegacyRoutes(mux)
	return mux
}

func (m *Module) registerServerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /servers", m.handleServers)
	mux.HandleFunc("POST /servers", m.handleAdoptServer)
	mux.HandleFunc("GET /servers/{id}", m.handleServer)
	mux.HandleFunc("DELETE /servers/{id}", m.handleUnregisterServer)
	mux.HandleFunc("GET /servers/{id}/databases", m.handleServerDatabases)
	mux.HandleFunc("POST /servers/{id}/databases", m.handleCreateServerDatabase)
	mux.HandleFunc("DELETE /servers/{id}/databases/{name}", m.handleDeleteServerDatabase)
	mux.HandleFunc("GET /servers/{id}/databases/{name}/backups", m.handleServerBackups)
	mux.HandleFunc("POST /servers/{id}/databases/{name}/backups", m.handleCreateServerBackup)
	mux.HandleFunc("DELETE /servers/{id}/databases/{name}/backups/{backup}", m.handleDeleteServerBackup)
	mux.HandleFunc("POST /servers/{id}/databases/{name}/backups/{backup}/restore", m.handleRestoreServerBackup)
	mux.HandleFunc("GET /servers/{id}/databases/{name}/backups/{backup}/download", m.handleDownloadServerBackup)
	mux.HandleFunc("GET /servers/{id}/users", m.handleServerUsers)
	mux.HandleFunc("POST /servers/{id}/users", m.handleCreateServerUser)
	mux.HandleFunc("DELETE /servers/{id}/users/{user}", m.handleDeleteServerUser)
	mux.HandleFunc("GET /servers/{id}/users/{user}/grants", m.handleServerUserGrants)
	mux.HandleFunc("POST /servers/{id}/users/{user}/grants", m.handleGrantServerUser)
	mux.HandleFunc("DELETE /servers/{id}/users/{user}/grants", m.handleRevokeServerUser)
	mux.HandleFunc("POST /servers/{id}/users/{user}/password", m.handleSetServerUserPassword)
}

func (m *Module) registerLegacyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /databases", m.handleList)
	mux.HandleFunc("POST /databases", m.handleRegister)
	mux.HandleFunc("POST /databases/probe", m.handleProbe)
	mux.HandleFunc("DELETE /databases/{id}", m.handleUnregister)
	mux.HandleFunc("GET /trash", m.handleTrash)
	mux.HandleFunc("POST /trash/{id}/restore", m.handleTrashRestore)
	mux.HandleFunc("DELETE /trash/{id}", m.handleTrashPurge)
	mux.HandleFunc("GET /databases/{id}/schema", m.handleSchema)
	mux.HandleFunc("GET /databases/{id}/management", m.handleManagement)
	mux.HandleFunc("POST /databases/{id}/management/enable", m.handleEnableManagement)
	mux.HandleFunc("POST /databases/{id}/management/disable", m.handleDisableManagement)
	mux.HandleFunc("GET /databases/{id}/backups", m.handleBackups)
	mux.HandleFunc("POST /databases/{id}/backups", m.handleCreateBackup)
	mux.HandleFunc("POST /databases/{id}/backups/{name}/approval", m.handleBackupApproval)
	mux.HandleFunc("POST /databases/{id}/backups/{name}/restore", m.handleRestoreBackup)
	mux.HandleFunc("DELETE /databases/{id}/backups/{name}", m.handleDeleteBackup)
	mux.HandleFunc("POST /databases/{id}/backups/{name}/clone/approval", m.handleCloneApproval)
	mux.HandleFunc("POST /databases/{id}/backups/{name}/clone", m.handleClone)
	mux.HandleFunc("POST /databases/{id}/import/approval", m.handleImportApproval)
	mux.HandleFunc("POST /databases/{id}/import", m.handleImport)
	mux.HandleFunc("GET /databases/{id}/users", m.handleUsers)
	mux.HandleFunc("GET /databases/{id}/users/{user}/grants", m.handleUserGrants)
	mux.HandleFunc("POST /databases/{id}/users/{user}/password/approval", m.handlePasswordApproval)
	mux.HandleFunc("POST /databases/{id}/users/{user}/password", m.handlePassword)
	mux.HandleFunc("POST /databases/{id}/grants/approval", m.handleGrantApproval)
	mux.HandleFunc("POST /databases/{id}/grants", m.handleGrant)
	mux.HandleFunc("POST /databases/{id}/grants/revoke/approval", m.handleRevokeApproval)
	mux.HandleFunc("POST /databases/{id}/grants/revoke", m.handleRevoke)
	mux.HandleFunc("GET /databases/{id}/catalog", m.handleCatalog)
	mux.HandleFunc("POST /databases/{id}/catalog/approval", m.handleCatalogApproval)
	mux.HandleFunc("POST /databases/{id}/catalog", m.handleCreateCatalog)
	mux.HandleFunc("POST /databases/{id}/catalog/{database}/approval", m.handleDropCatalogApproval)
	mux.HandleFunc("DELETE /databases/{id}/catalog/{database}", m.handleDropCatalog)
	mux.HandleFunc("POST /databases/{id}/users/approval", m.handleCreateUserApproval)
	mux.HandleFunc("POST /databases/{id}/users", m.handleCreateUser)
	mux.HandleFunc("POST /databases/{id}/users/{user}/drop/approval", m.handleDropUserApproval)
	mux.HandleFunc("DELETE /databases/{id}/users/{user}", m.handleDropUser)
	mux.HandleFunc("POST /databases/{id}/preview", m.handlePreview)
	mux.HandleFunc("POST /databases/{id}/query", m.handleQuery)
	mux.HandleFunc("PUT /databases/{id}/query-enabled", m.handleSetQueryEnabled)
}

// Resources declares the operator's file roots so invoke can check the
// database.import/export path arguments before a human is asked to approve
// them. The module itself rechecks the same roots in-process.
func (m *Module) Resources() tool.Resources {
	return tool.Resources{Roots: m.databasePathRoots()}
}
