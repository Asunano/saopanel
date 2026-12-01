// Package redis is the panel-facing Redis management module.
//
// It never reads redis.pass and never runs redis-cli. Read/delete/backup work
// goes through the fixed redis.manage agent tool; backup list and download are
// local reads of the shared state/backups/redis directory. Every route is
// administrator-only.
//
// v1 is deliberately limited to a co-located panel/agent node: the node hub
// does not route a Redis request to a chosen remote node, and the panel reads
// the backup directory from its own DataDir.
package redis

import (
	"context"
	"net/http"
	"sync"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/redis).
const Name = "redis"

// Deps wires the local backup directory. DataDir is the installation root, the
// same value given to the co-located agent: backups live in
// <DataDir>/state/backups/redis.
type Deps struct {
	DataDir string
}

// Module implements registry.Module.
type Module struct {
	mu   sync.RWMutex
	deps Deps
	call Caller
}

// New builds a module. The zero value lists an empty backup directory and
// refuses every agent operation until SetAgent is called.
func New(d Deps) *Module { return &Module{deps: d} }

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "Redis", Icon: "database", Order: 135, Group: "站点"}
}

func (*Module) Depends() []string { return nil }

func (*Module) Register(*registry.Registry) error { return nil }
func (*Module) Start(context.Context) error       { return nil }
func (*Module) Stop(context.Context) error        { return nil }

// Routes declares the page. The view is compiled under web/src/views/redis;
// the mainline mounts it in ModuleView when the shared wiring lands.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path: "/redis", Title: "Redis", Kind: registry.RouteBuiltin, Component: "redis",
	}}
}

// HTTP serves the module under /api/redis/. The registry strips the mount.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", m.handleStatus)
	mux.HandleFunc("GET /keys", m.handleKeys)
	mux.HandleFunc("GET /key", m.handleKey)
	mux.HandleFunc("DELETE /key", m.handleDeleteKey)
	mux.HandleFunc("GET /backups", m.handleBackups)
	mux.HandleFunc("POST /backups", m.handleCreateBackup)
	mux.HandleFunc("GET /backups/{name}", m.handleDownload)
	return mux
}

// Resources declares the local read-only backup tree.
func (m *Module) Resources() tool.Resources {
	return tool.Resources{Roots: []string{m.dataDir()}}
}

func (m *Module) dataDir() string {
	if m.deps.DataDir != "" {
		return m.deps.DataDir
	}
	return defaultDataDir()
}
