package database

import (
	"context"
	"strings"
)

// ServerDatabases lists the catalog and records what it sees. An unreachable
// server still answers with the last known catalog, marked stale, so the page
// can show the server and its state instead of turning into an empty error.
func (m *Module) ServerDatabases(ctx context.Context, id string) (ServerDatabases, error) {
	if err := requireAdmin(ctx); err != nil {
		return ServerDatabases{}, err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		return ServerDatabases{}, err
	}
	if err := requireServerEngine(srv.Engine); err != nil {
		return ServerDatabases{}, err
	}
	stored, err := m.servers.ListDatabases(ctx, srv.ID)
	if err != nil {
		return ServerDatabases{}, err
	}
	for _, db := range stored {
		if err := m.cleanupPreDropBackups(ctx, srv.ID, db.Name); err != nil {
			m.deps.Logger.Warn("database.pre_drop_cleanup",
				"server", srv.ID, "database", db.Name, "err", err)
		}
	}
	res := ServerDatabases{Server: srv, Databases: stored}
	entries, err := m.fetchServerCatalog(ctx, srv)
	if err != nil {
		res.Stale = true
		res.Warning = err.Error()
		res.Server.State = serverStateDegraded
		_ = m.servers.SetServerState(ctx, srv.ID, serverStateDegraded, false)
		m.audit(ctx, "database.server_databases", srv.ID, srv.Engine,
			map[string]any{"stale": true, "error": codeOf(err)})
		return res, nil
	}
	databases, err := m.reconcileDatabases(ctx, srv, entries)
	if err != nil {
		return ServerDatabases{}, err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	res.Server.State = serverStateRunning
	res.Server.LastOKAt = m.deps.Now().UTC()
	res.Databases = databases
	m.audit(ctx, "database.server_databases", srv.ID, srv.Engine,
		map[string]any{"databases": len(databases)})
	return res, nil
}

func (m *Module) fetchServerCatalog(ctx context.Context, srv Server) ([]CatalogEntry, error) {
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return queryCatalog(ctx, s, serverSource(srv))
}

func (m *Module) reconcileDatabases(ctx context.Context, srv Server, entries []CatalogEntry) ([]Database, error) {
	keep := map[string]bool{}
	out := make([]Database, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		db, err := m.servers.UpsertDatabase(ctx, Database{
			ID: serverDatabaseID(srv.ID, name), ServerID: srv.ID, Name: name,
			State: databaseStateReady, SizeBytes: entry.SizeBytes,
		})
		if err != nil {
			return nil, err
		}
		keep[db.ID] = true
		out = append(out, db)
	}
	return out, m.removeMissingDatabases(ctx, srv.ID, keep)
}

func (m *Module) removeMissingDatabases(ctx context.Context, serverID string, keep map[string]bool) error {
	stored, err := m.servers.ListDatabases(ctx, serverID)
	if err != nil {
		return err
	}
	for _, db := range stored {
		if keep[db.ID] {
			continue
		}
		if err := m.servers.DeleteDatabase(ctx, db.ID); err != nil {
			return err
		}
	}
	return nil
}

// CreateServerDatabase is the human administrator path: signed-in admin,
// validated name, typed confirmation, then CREATE DATABASE. It does not mint or
// consume an AI approval nonce.
func (m *Module) CreateServerDatabase(ctx context.Context, id string, in CreateServerDatabaseInput) (Database, error) {
	if err := requireAdmin(ctx); err != nil {
		m.auditCreate(ctx, id, in.Name, err)
		return Database{}, err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		m.auditCreate(ctx, id, in.Name, err)
		return Database{}, err
	}
	if err := requireServerEngine(srv.Engine); err != nil {
		m.auditCreate(ctx, id, in.Name, err)
		return Database{}, err
	}
	if srv.ManagementMode == managementReadonly {
		err := coded(CodeServerMode, "database server is read-only")
		m.auditCreate(ctx, id, in.Name, err)
		return Database{}, err
	}
	name := strings.TrimSpace(in.Name)
	if err := validateCatalogName(srv.Engine, name); err != nil {
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	if systemDatabase(srv.Engine, name) {
		err := coded(CodeCatalogInvalid, "system databases cannot be created")
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	if strings.TrimSpace(in.Confirm) != name {
		err := coded(CodeConfirmInvalid, "confirm must equal the database name")
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	charset, err := normalizeServerCharset(srv.Engine, in.Charset)
	if err != nil {
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	if err := m.execCreateDatabase(ctx, srv, name, charset); err != nil {
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	db, err := m.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID(srv.ID, name), ServerID: srv.ID, Name: name,
		Charset: charset, State: databaseStateReady,
	})
	if err != nil {
		err = coded(CodeInternal, "database was created but the panel could not record it; refresh the list")
		m.auditCreate(ctx, id, name, err)
		return Database{}, err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	m.audit(ctx, "database.server_create_database", srv.ID, srv.Engine,
		map[string]any{"database": name, "charset": charset})
	return db, nil
}

// DeleteServerDatabase is the destructive counterpart of
// CreateServerDatabase. It deliberately carries no approval nonce: an admin
// must type the database name, and that confirmation is checked before the
// panel opens an administrative session. A pre-drop dump job must finish with
// a non-empty artifact before DROP is issued.
func (m *Module) DeleteServerDatabase(ctx context.Context, id, name, confirm string) error {
	name = strings.TrimSpace(name)
	if err := requireAdmin(ctx); err != nil {
		m.auditDrop(ctx, id, name, err)
		return err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		m.auditDrop(ctx, id, name, err)
		return err
	}
	if err := requireServerWritable(srv); err != nil {
		m.auditDrop(ctx, id, name, err)
		return err
	}
	if err := checkServerDatabaseDrop(srv, name); err != nil {
		m.auditDrop(ctx, id, name, err)
		return err
	}
	if strings.TrimSpace(confirm) != name {
		err := coded(CodeConfirmInvalid, "confirm must equal the database name")
		m.auditDrop(ctx, id, name, err)
		return err
	}
	if _, err := m.serverAdminDSN(srv); err != nil {
		m.auditDrop(ctx, id, name, err)
		return err
	}
	return m.dropServerDatabaseWithSafetyBackup(ctx, srv, name)
}

func (m *Module) dropServerDatabaseWithSafetyBackup(ctx context.Context, srv Server, name string) error {
	mu := m.lock("drop:" + srv.ID + ":" + name)
	mu.Lock()
	defer mu.Unlock()

	start, err := m.startPreDropBackup(ctx, srv, name)
	if err != nil {
		m.auditDropBackup(ctx, srv, name, start.Name, start.jobID(), err)
		return err
	}
	backup, err := m.waitPreDropBackup(ctx, srv, name, start)
	if err != nil {
		m.auditDropBackup(ctx, srv, name, start.Name, start.jobID(), err)
		return err
	}
	if ctx.Err() != nil {
		err := coded(CodeDropCanceled, "request canceled before the database drop; database was not dropped")
		m.auditDropBackup(ctx, srv, name, start.Name, start.jobID(), err)
		return err
	}
	if err := m.dropDatabase(ctx, srv, name); err != nil {
		m.auditDropBackup(ctx, srv, name, start.Name, start.jobID(), err)
		return err
	}
	if err := m.servers.DeleteDatabase(ctx, serverDatabaseID(srv.ID, name)); err != nil {
		err = coded(CodeInternal, "database was dropped but the panel could not update its catalog; refresh the list")
		m.auditDropBackup(ctx, srv, name, start.Name, start.jobID(), err)
		return err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	m.audit(ctx, "database.server_drop_database", srv.ID, srv.Engine,
		map[string]any{
			"database":      name,
			"safety_backup": backup.BackupName,
			"job":           start.jobID(),
		})
	m.cleanupAfterDrop(ctx, srv, name)
	return nil
}

func (m *Module) execDropDatabase(ctx context.Context, srv Server, name string) error {
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		return err
	}
	defer s.Close()
	stmt := mysqlDropSQL(name)
	if srv.Engine == enginePostgres {
		stmt = pgDropSQL(name)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(srv.Engine, err)
	}
	return nil
}

func checkServerDatabaseDrop(srv Server, name string) error {
	name = strings.TrimSpace(name)
	if err := validateCatalogName(srv.Engine, name); err != nil {
		return err
	}
	if systemDatabase(srv.Engine, name) {
		return coded(CodeCatalogInvalid, "system databases cannot be dropped")
	}
	return nil
}

func (m *Module) auditDrop(ctx context.Context, id, name string, err error) {
	m.audit(ctx, "database.server_drop_database", id, "", map[string]any{
		"database": name, "error": codeOf(err),
	})
}

func (m *Module) auditDropBackup(ctx context.Context, srv Server, database, backup, job string, err error) {
	extra := map[string]any{"database": database, "error": codeOf(err)}
	if backup != "" {
		extra["safety_backup"] = backup
	}
	if job != "" {
		extra["job"] = job
	}
	m.audit(ctx, "database.server_drop_database", srv.ID, srv.Engine, extra)
}

func (m *Module) execCreateDatabase(ctx context.Context, srv Server, name, charset string) error {
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		return err
	}
	defer s.Close()
	stmt := mysqlCreateSQLWithCharset(name, charset)
	if srv.Engine == enginePostgres {
		stmt = pgCreateSQL(name)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(srv.Engine, err)
	}
	return nil
}

func (m *Module) auditCreate(ctx context.Context, id, name string, err error) {
	m.audit(ctx, "database.server_create_database", id, "", map[string]any{
		"database": name, "error": codeOf(err),
	})
}

func normalizeServerCharset(engine, raw string) (string, error) {
	charset := strings.TrimSpace(raw)
	if engine == enginePostgres {
		if charset == "" || strings.EqualFold(charset, "utf8") {
			return "UTF8", nil
		}
		return "", coded(CodeCatalogInvalid, "PostgreSQL databases use UTF8")
	}
	if charset == "" {
		return "utf8mb4", nil
	}
	if strings.EqualFold(charset, "utf8mb4") {
		return "utf8mb4", nil
	}
	return "", coded(CodeCatalogInvalid, "MySQL databases use utf8mb4")
}

func serverDatabaseID(serverID, name string) string {
	return serverID + ":" + name
}

func requireServerEngine(engine string) error {
	switch engine {
	case engineMySQL, enginePostgres:
		return nil
	default:
		return coded(CodeEngine, "database server engine is not supported")
	}
}

func requireServerWritable(srv Server) error {
	if err := requireServerEngine(srv.Engine); err != nil {
		return err
	}
	if srv.ManagementMode == managementReadonly {
		return coded(CodeServerMode, "database server is read-only")
	}
	return nil
}
