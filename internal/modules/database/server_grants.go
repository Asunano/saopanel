package database

// Server-level grants. MySQL can grant across databases from one session;
// PostgreSQL object privileges only exist inside the target database, so this
// path opens a second administrative session there instead of borrowing the
// postgres maintenance connection.

import (
	"context"
	"strings"
)

type serverGrantTarget struct {
	server     Server
	user       string
	host       string
	database   string
	schema     string
	table      string
	privileges []string
}

// ServerUserGrants lists one account's grants. PostgreSQL requires database
// because its catalog is per-database; MySQL may omit it and gets the
// server-wide SHOW GRANTS listing.
func (m *Module) ServerUserGrants(ctx context.Context, id, user, host, database string) (ServerGrantList, error) {
	target, err := m.serverGrantAccount(ctx, id, user, host)
	if err != nil {
		return ServerGrantList{}, err
	}
	required := target.server.Engine == enginePostgres
	target.database, err = prepareGrantDatabase(target.server.Engine, database, required)
	if err != nil {
		return ServerGrantList{}, err
	}
	s, err := m.openServerGrantSession(ctx, target)
	if err != nil {
		return ServerGrantList{}, err
	}
	defer s.Close()
	if err := requireServerAccount(ctx, s, target.server.Engine, target.user, target.host); err != nil {
		return ServerGrantList{}, err
	}
	grants, err := queryGrants(ctx, s, target.user, target.host)
	if err != nil {
		return ServerGrantList{}, err
	}
	m.audit(ctx, "database.server_grants", target.server.ID, target.server.Engine,
		map[string]any{"user": target.user, "host": target.host, "database": target.database})
	return ServerGrantList{
		Server: target.server, User: User{Name: target.user, Host: target.host},
		Database: target.database, Grants: grants,
	}, nil
}

// GrantServerUser applies privileges directly for a signed-in administrator.
func (m *Module) GrantServerUser(ctx context.Context, id, user string, in ServerGrantInput) error {
	return m.changeServerGrant(ctx, id, user, in, false)
}

// RevokeServerUser removes the same privilege set. Confirm must repeat the
// account name; a grant is additive, a revoke is not.
func (m *Module) RevokeServerUser(ctx context.Context, id, user string, in ServerGrantInput) error {
	return m.changeServerGrant(ctx, id, user, in, true)
}

func (m *Module) changeServerGrant(ctx context.Context, id, user string, in ServerGrantInput, revoke bool) error {
	target, err := m.prepareServerGrant(ctx, id, user, in, revoke)
	if err != nil {
		m.auditServerGrant(ctx, id, user, in, revoke, err)
		return err
	}
	s, err := m.openServerGrantSession(ctx, target)
	if err != nil {
		m.auditServerGrant(ctx, id, user, in, revoke, err)
		return err
	}
	defer s.Close()
	if err := requireServerAccount(ctx, s, target.server.Engine, target.user, target.host); err != nil {
		m.auditServerGrant(ctx, id, user, in, revoke, err)
		return err
	}
	if err := execServerGrant(ctx, s, target, revoke); err != nil {
		m.auditServerGrant(ctx, id, user, in, revoke, err)
		return err
	}
	_ = m.servers.SetServerState(ctx, target.server.ID, serverStateRunning, true)
	event := "database.server_grant"
	if revoke {
		event = "database.server_revoke"
	}
	m.audit(ctx, event, target.server.ID, target.server.Engine, map[string]any{
		"user": target.user, "host": target.host, "database": target.database,
		"schema": target.schema, "table": target.table, "privileges": target.privileges,
	})
	return nil
}

func (m *Module) prepareServerGrant(ctx context.Context, id, user string, in ServerGrantInput, revoke bool) (serverGrantTarget, error) {
	target, err := m.serverGrantAccount(ctx, id, user, in.Host)
	if err != nil {
		return serverGrantTarget{}, err
	}
	target.database, err = prepareGrantDatabase(target.server.Engine, in.Database, true)
	if err != nil {
		return serverGrantTarget{}, err
	}
	target.privileges, err = normalizePrivileges(target.server.Engine, in.Privileges)
	if err != nil {
		return serverGrantTarget{}, err
	}
	if target.schema, target.table, err = prepareGrantObjectScope(
		target.server.Engine, target.database, in.Schema, in.Table); err != nil {
		return serverGrantTarget{}, err
	}
	if revoke && strings.TrimSpace(in.Confirm) != target.user {
		return serverGrantTarget{}, coded(CodeConfirmInvalid, "confirm must equal the user name")
	}
	return target, nil
}

func (m *Module) serverGrantAccount(ctx context.Context, id, user, host string) (serverGrantTarget, error) {
	if err := requireAdmin(ctx); err != nil {
		return serverGrantTarget{}, err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		return serverGrantTarget{}, err
	}
	if err := requireServerWritable(srv); err != nil {
		return serverGrantTarget{}, err
	}
	user = strings.TrimSpace(user)
	host = serverUserHost(srv.Engine, host)
	if err := validateAccount(srv.Engine, user, host); err != nil {
		return serverGrantTarget{}, err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return serverGrantTarget{}, err
	}
	return serverGrantTarget{server: srv, user: user, host: host}, nil
}

func prepareGrantDatabase(engine, raw string, required bool) (string, error) {
	database := strings.TrimSpace(raw)
	if database == "" {
		if required {
			return "", coded(CodeGrantDatabaseRequired,
				"a target database is required for this grant operation")
		}
		return "", nil
	}
	if err := validateCatalogName(engine, database); err != nil {
		return "", err
	}
	if systemDatabase(engine, database) {
		return "", coded(CodeCatalogInvalid, "privileges cannot be changed on a system database")
	}
	return database, nil
}

func prepareGrantObjectScope(engine, database, schema, table string) (string, string, error) {
	schema = strings.TrimSpace(schema)
	table = strings.TrimSpace(table)
	if engine == engineMySQL {
		if schema != "" && schema != database {
			return "", "", coded(CodeGrantInvalid, "MySQL schema must equal the database name")
		}
		if table != "" && !identRE.MatchString(table) {
			return "", "", coded(CodeGrantInvalid, "invalid MySQL table name")
		}
		return database, table, nil
	}
	if schema == "" {
		schema = "public"
	}
	if !pgRoleRE.MatchString(schema) {
		return "", "", coded(CodeGrantInvalid, "invalid PostgreSQL schema name")
	}
	lowerSchema := strings.ToLower(schema)
	if lowerSchema == "information_schema" || strings.HasPrefix(lowerSchema, "pg_") {
		return "", "", coded(CodeGrantInvalid, "system schemas cannot be granted through the panel")
	}
	if table != "" && !pgRoleRE.MatchString(table) {
		return "", "", coded(CodeGrantInvalid, "invalid PostgreSQL table name")
	}
	return schema, table, nil
}

func (m *Module) openServerGrantSession(ctx context.Context, target serverGrantTarget) (*remoteSession, error) {
	if target.server.Engine == enginePostgres || target.database != "" {
		return m.openServerAdminSessionForDatabase(ctx, target.server, target.database)
	}
	return m.openServerAdminSession(ctx, target.server)
}

func execServerGrant(ctx context.Context, s *remoteSession, target serverGrantTarget, revoke bool) error {
	stmts := serverGrantStatements(target, revoke)
	if target.server.Engine == engineMySQL {
		if _, err := s.conn.ExecContext(ctx, stmts[0]); err != nil {
			return remoteError(target.server.Engine, err)
		}
		return nil
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return remoteError(target.server.Engine, err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return remoteError(target.server.Engine, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return remoteError(target.server.Engine, err)
	}
	return nil
}

// serverGrantStatements is pure so the exact SQL shape is testable without a
// server. PostgreSQL needs the default-privilege statement only when the grant
// covers all current tables; a table-specific grant must stay table-specific.
func serverGrantStatements(target serverGrantTarget, revoke bool) []string {
	verb := "GRANT"
	if revoke {
		verb = "REVOKE"
	}
	if target.server.Engine == enginePostgres {
		scope := grantScope{Schema: target.schema, All: target.table == ""}
		if target.table != "" {
			scope.Table = target.table
		}
		stmts := []string{pgGrantSQL(verb, scope, target.user, target.privileges)}
		if target.table == "" {
			stmts = append(stmts, pgDefaultPrivilegesSQL(verb, target.schema, target.user, target.privileges))
		}
		return stmts
	}
	scope := target.database + ".*"
	if target.table != "" {
		scope = target.database + "." + target.table
	}
	return []string{mysqlGrantSQL(verb, target.user, target.host, scope, target.privileges)}
}

func (m *Module) auditServerGrant(ctx context.Context, id, user string, in ServerGrantInput, revoke bool, err error) {
	event := "database.server_grant"
	if revoke {
		event = "database.server_revoke"
	}
	m.audit(ctx, event, id, "", map[string]any{
		"user": user, "host": in.Host, "database": in.Database,
		"schema": in.Schema, "table": in.Table,
		"privileges": in.Privileges, "error": codeOf(err),
	})
}
