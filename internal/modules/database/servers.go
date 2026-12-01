package database

import (
	"context"
	"net/url"
	"strings"
)

// ListServers is the server-first entry point. Discovery runs before the read
// so a database installed from the app store appears without a second action.
// A discovery failure is logged and does not hide servers already registered.
func (m *Module) ListServers(ctx context.Context) (ServerList, error) {
	if err := requireAdmin(ctx); err != nil {
		return ServerList{}, err
	}
	// Database pages call this on every load. The pre-drop sweep is local-only
	// and best effort: an unreadable backup tree must not hide the server list.
	if err := m.cleanupAllPreDropBackups(ctx); err != nil && m.deps.Logger != nil {
		m.deps.Logger.Warn("database.pre_drop_cleanup_all", "err", err)
	}
	if err := m.syncLocalServers(ctx); err != nil {
		if m.deps.Logger != nil {
			m.deps.Logger.Warn("database.server_sync", "err", err)
		}
	}
	servers, err := m.servers.ListServers(ctx)
	if err != nil {
		return ServerList{}, err
	}
	return ServerList{Servers: servers, Count: len(servers)}, nil
}

// GetServer returns one server without contacting it.
func (m *Module) GetServer(ctx context.Context, id string) (Server, error) {
	if err := requireAdmin(ctx); err != nil {
		return Server{}, err
	}
	id = strings.TrimSpace(id)
	if !sourceID.MatchString(id) {
		return Server{}, coded(CodePathInvalid, "invalid database server id")
	}
	return m.servers.GetServer(ctx, id)
}

// syncLocalServers registers the MariaDB/PostgreSQL packages the app store
// installed on this host. The socket is the proof the server is running; the
// local managed server is authenticated with the database's own saopanel
// account over a socket owned by the shared saopanel-db group. No root or
// postgres credential is stored in the panel.
func (m *Module) syncLocalServers(ctx context.Context) error {
	if m.deps.LocalApps == nil {
		return nil
	}
	apps, err := m.deps.LocalApps.Installed(ctx)
	if err != nil {
		return err
	}
	live := make(map[string]localProvider, 2)
	var first error
	for _, engine := range []string{engineMySQL, enginePostgres} {
		want, ok := localEngineFor(engine)
		if !ok {
			continue
		}
		provider, found := pickProvider(want, apps)
		if !found || !provider.listening() {
			continue
		}
		live[engine] = provider
		if err := m.registerLocalProvider(ctx, provider); err != nil {
			m.deps.Logger.Warn("database.server_register",
				"app", provider.AppID, "engine", engine, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	// An uninstalled app keeps its data directory and its server row (the row
	// carries the socket and the app id the reinstall will reuse). The row must
	// not keep claiming "running" while nothing listens: mark it degraded and
	// let the next discovery after a reinstall flip it back. Adopted/readonly
	// rows are never touched.
	if err := m.markMissingLocalServers(ctx, live); err != nil && first == nil {
		first = err
	}
	return first
}

// markMissingLocalServers demotes managed socket rows whose package is gone or
// no longer listening. It is deliberately conservative: only rows this panel
// registered (managed, local node, an app id) are eligible, so an adopted
// credential or an external server is left exactly as the operator set it.
func (m *Module) markMissingLocalServers(ctx context.Context, live map[string]localProvider) error {
	servers, err := m.servers.ListServers(ctx)
	if err != nil {
		return err
	}
	for _, srv := range servers {
		if srv.ManagementMode != managementManaged || srv.NodeID != localNodeID ||
			strings.TrimSpace(srv.AppID) == "" {
			continue
		}
		if provider, ok := live[srv.Engine]; ok && provider.AppID == srv.AppID {
			continue
		}
		if srv.State == serverStateDegraded {
			continue
		}
		if err := m.servers.SetServerState(ctx, srv.ID, serverStateDegraded, false); err != nil {
			if m.deps.Logger != nil {
				m.deps.Logger.Warn("database.server_missing_state",
					"server", srv.ID, "app", srv.AppID, "err", err)
			}
			continue
		}
		m.audit(ctx, "database.server_missing", srv.ID, srv.Engine, map[string]any{
			"app": srv.AppID, "state": serverStateDegraded,
		})
	}
	return nil
}

func localEngineFor(engine string) (localEngine, bool) {
	for _, want := range localEngines {
		if want.Engine == engine {
			return want, true
		}
	}
	return localEngine{}, false
}

func (m *Module) registerLocalProvider(ctx context.Context, provider localProvider) error {
	mu := m.lock(provider.AppID)
	mu.Lock()
	defer mu.Unlock()

	serverID := provider.AppID
	existing, getErr := m.servers.GetServer(ctx, serverID)
	created := codeOf(getErr) == CodeServerNotFound
	if getErr != nil && !created {
		return getErr
	}
	if !created && existing.ManagementMode != managementManaged {
		if m.deps.Logger != nil {
			m.deps.Logger.Warn("database.server_auto_register_skipped",
				"app", provider.AppID, "engine", provider.Engine,
				"management_mode", existing.ManagementMode)
		}
		m.audit(ctx, "database.server_auto_register_skipped", serverID,
			provider.Engine, map[string]any{
				"app": provider.AppID, "management_mode": existing.ManagementMode,
			})
		return nil
	}
	err := m.servers.UpsertServer(ctx, Server{
		ID: serverID, NodeID: localNodeID, Engine: provider.Engine,
		Listen: provider.socketPath(), ManagementMode: managementManaged,
		AppID: provider.AppID, AuthMode: authModeSocket,
		Capabilities: provider.Capabilities, State: serverStateRunning,
	})
	if err != nil {
		return err
	}
	// Only after the row is on the socket path is the old credential safe to
	// remove: a failed upsert must leave a secret-backed server manageable.
	if err := m.removeServerAdminSecret(serverID); err != nil {
		if m.deps.Logger != nil {
			m.deps.Logger.Warn("database.server_secret_cleanup",
				"app", provider.AppID, "err", err)
		}
	}
	if created {
		m.audit(ctx, "database.server_auto_register", serverID, provider.Engine,
			map[string]any{"app": provider.AppID, "listen": provider.socketPath()})
	}
	return nil
}

func (m *Module) openServerAdminSession(ctx context.Context, srv Server) (*remoteSession, error) {
	return m.openServerAdminSessionForDatabase(ctx, srv, "")
}

func (m *Module) openServerAdminSessionForDatabase(ctx context.Context, srv Server, database string) (*remoteSession, error) {
	dsn, err := m.serverAdminDSN(srv)
	if err != nil {
		return nil, err
	}
	spec, err := parseAdminDSN(srv.Engine, dsn)
	if err != nil {
		return nil, err
	}
	var s *remoteSession
	if database == "" {
		s, err = openAdminSpec(ctx, spec)
	} else {
		s, err = openAdminDatabaseSpec(ctx, spec, database)
	}
	if err != nil {
		return nil, err
	}
	if srv.Engine == engineMySQL {
		_, _ = s.conn.ExecContext(ctx, sessionTimeoutSQL(s.isMariaDB(ctx), 30))
	}
	return s, nil
}

func (m *Module) serverAdminDSN(srv Server) (string, error) {
	if srv.AuthMode == authModeSocket {
		return localManagedDSN(srv)
	}
	if strings.TrimSpace(srv.AdminSecretRef) == "" {
		return "", coded(CodeSecretMissing, "database server has no admin credential")
	}
	return m.readServerAdminSecret(srv.ID)
}

// localManagedDSN is the panel's own account on a packaged server. MariaDB
// authenticates it through unix_socket and PostgreSQL through peer, so the DSN
// has no password and parseAdminDSN keeps it inside paths.RunDir().
func localManagedDSN(srv Server) (string, error) {
	listen := strings.TrimSpace(srv.Listen)
	if listen == "" || strings.ContainsAny(listen, "\r\n\x00") {
		return "", coded(CodeDSNInvalid, "managed database server has no socket address")
	}
	switch srv.Engine {
	case engineMySQL:
		if strings.ContainsAny(listen, ")@") {
			return "", coded(CodeDSNInvalid, "managed database socket path is invalid")
		}
		return "mysql://saopanel@unix(" + listen + ")/mysql", nil
	case enginePostgres:
		return "postgres://saopanel@/postgres?host=" + url.QueryEscape(listen), nil
	default:
		return "", coded(CodeEngine, "database server engine is not supported")
	}
}

func serverSource(srv Server) Source {
	return Source{ID: srv.ID, Engine: srv.Engine, DisplayName: srv.ID, ReadOnly: false}
}
