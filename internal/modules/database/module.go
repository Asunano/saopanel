// Package database is the M4-A read-only database inventory module.
//
// It registers existing databases explicitly, reads their schema, and serves
// bounded, redacted preview/query results. It never writes to a target
// database: SQLite is opened mode=ro with PRAGMA query_only; MySQL and
// Postgres use a read-only session/transaction with a statement timeout. The
// query layer also rejects obvious write statements as defense in depth.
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
	return mux
}

// Resources declares nothing: the module reads files the operator registered
// and writes only its own table and secret directory.
func (*Module) Resources() tool.Resources { return tool.Resources{} }
