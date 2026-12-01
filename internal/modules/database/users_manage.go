package database

import (
	"context"
	"strings"
)

type GrantInput struct {
	User       string   `json:"user"`
	Host       string   `json:"host"`
	Scope      string   `json:"scope"`
	Privileges []string `json:"privileges"`
	Confirm    string   `json:"confirm"`
}

func validatePassword(password string) error {
	if len(password) < 8 || len(password) > 256 ||
		strings.ContainsRune(password, 0) || strings.ContainsAny(password, "\r\n") {
		return coded(CodePasswordInvalid, "password must be 8..256 bytes without NUL or newlines")
	}
	return nil
}

func (m *Module) PasswordApproval(ctx context.Context, id, user, host, confirm string) (string, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return "", err
	}
	if err := validateAccount(src.Engine, user, host); err != nil {
		return "", err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return "", err
	}
	if strings.TrimSpace(confirm) != user {
		return "", coded(CodeConfirmInvalid, "confirm must equal the user name")
	}
	nonce, err := m.mintApproval(ctx, "database.password",
		userApprovalArgs{ID: id, User: user, Host: host})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.password_approval", id, src.Engine, map[string]any{"user": user, "host": host})
	return nonce, nil
}

func (m *Module) SetPassword(ctx context.Context, id, user, host, password, nonce string) error {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return err
	}
	if err := validateAccount(src.Engine, user, host); err != nil {
		return err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return err
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	payload := userApprovalArgs{ID: id, User: user, Host: host}
	if err := m.consumeApproval(ctx, "database.password", nonce, payload); err != nil {
		return err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return err
	}
	defer s.Close()
	stmt := mysqlPasswordSQL(user, host, password)
	if src.Engine == enginePostgres {
		stmt = pgPasswordSQL(user, password)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(src.Engine, err)
	}
	m.audit(ctx, "database.password", id, src.Engine, map[string]any{"user": user, "host": host})
	return nil
}

func (m *Module) GrantApproval(ctx context.Context, id string, in GrantInput, revoke bool) (string, error) {
	src, privileges, _, err := m.prepareGrant(ctx, id, in)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Confirm) != in.User {
		return "", coded(CodeConfirmInvalid, "confirm must equal the user name")
	}
	tool := "database.grant"
	if revoke {
		tool = "database.revoke"
	}
	nonce, err := m.mintApproval(ctx, tool, grantApprovalArgs{
		ID: id, User: in.User, Host: in.Host, Scope: strings.TrimSpace(in.Scope), Privileges: privileges,
	})
	if err != nil {
		return "", err
	}
	m.audit(ctx, tool+"_approval", id, src.Engine, map[string]any{
		"user": in.User, "scope": in.Scope, "privileges": privileges,
	})
	return nonce, nil
}

func (m *Module) ApplyGrant(ctx context.Context, id string, in GrantInput, nonce string, revoke bool) error {
	src, privileges, scope, err := m.prepareGrant(ctx, id, in)
	if err != nil {
		return err
	}
	tool := "database.grant"
	if revoke {
		tool = "database.revoke"
	}
	payload := grantApprovalArgs{
		ID: id, User: in.User, Host: in.Host, Scope: strings.TrimSpace(in.Scope), Privileges: privileges,
	}
	if err := m.consumeApproval(ctx, tool, nonce, payload); err != nil {
		return err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return err
	}
	defer s.Close()
	verb := "GRANT"
	if revoke {
		verb = "REVOKE"
	}
	stmt := mysqlGrantSQL(verb, in.User, in.Host, strings.TrimSpace(in.Scope), privileges)
	if src.Engine == enginePostgres {
		stmt = pgGrantSQL(verb, scope, in.User, privileges)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(src.Engine, err)
	}
	m.audit(ctx, tool, id, src.Engine, map[string]any{
		"user": in.User, "scope": in.Scope, "privileges": privileges,
	})
	return nil
}

func (m *Module) prepareGrant(ctx context.Context, id string, in GrantInput) (Source, []string, grantScope, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return Source{}, nil, grantScope{}, err
	}
	if err := validateAccount(src.Engine, in.User, in.Host); err != nil {
		return Source{}, nil, grantScope{}, err
	}
	if err := rejectProtectedAccount(in.User); err != nil {
		return Source{}, nil, grantScope{}, err
	}
	privileges, err := normalizePrivileges(src.Engine, in.Privileges)
	if err != nil {
		return Source{}, nil, grantScope{}, err
	}
	scope, err := parseGrantScope(src.Engine, in.Scope)
	if err != nil {
		return Source{}, nil, grantScope{}, err
	}
	return src, privileges, scope, nil
}

func (m *Module) ListCatalog(ctx context.Context, id string) (CatalogList, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return CatalogList{}, err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return CatalogList{}, err
	}
	defer s.Close()
	entries, err := queryCatalog(ctx, s, src)
	if err != nil {
		return CatalogList{}, err
	}
	m.audit(ctx, "database.catalog", id, src.Engine, map[string]any{"databases": len(entries)})
	return CatalogList{Source: src, Databases: entries}, nil
}

func queryCatalog(ctx context.Context, s *remoteSession, src Source) ([]CatalogEntry, error) {
	if s.engine == enginePostgres {
		return queryPostgresCatalog(ctx, s, src)
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT s.SCHEMA_NAME,
			COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0)
		FROM information_schema.SCHEMATA s
		LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
		WHERE s.SCHEMA_NAME NOT IN ('mysql','information_schema','performance_schema','sys')
		GROUP BY s.SCHEMA_NAME ORDER BY s.SCHEMA_NAME`)
	if err != nil {
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []CatalogEntry{}
	for rows.Next() {
		var e CatalogEntry
		if err := rows.Scan(&e.Name, &e.SizeBytes); err != nil {
			return nil, remoteError(s.engine, err)
		}
		e.Current = e.Name == src.Database
		out = append(out, e)
	}
	return out, remoteError(s.engine, rows.Err())
}

func queryPostgresCatalog(ctx context.Context, s *remoteSession, src Source) ([]CatalogEntry, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT datname,
			CASE WHEN has_database_privilege(datname, 'CONNECT')
				THEN pg_database_size(datname) ELSE 0 END
		FROM pg_database WHERE NOT datistemplate ORDER BY datname`)
	if err != nil {
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []CatalogEntry{}
	for rows.Next() {
		var e CatalogEntry
		if err := rows.Scan(&e.Name, &e.SizeBytes); err != nil {
			return nil, remoteError(s.engine, err)
		}
		e.Current = e.Name == src.Database
		out = append(out, e)
	}
	return out, remoteError(s.engine, rows.Err())
}

func (m *Module) CatalogApproval(ctx context.Context, id, name, confirm string) (string, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return "", err
	}
	if err := validateCatalogName(src.Engine, name); err != nil {
		return "", err
	}
	if strings.TrimSpace(confirm) != name {
		return "", coded(CodeConfirmInvalid, "confirm must equal the database name")
	}
	nonce, err := m.mintApproval(ctx, "database.create_database", catalogApprovalArgs{ID: id, Name: name})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.create_database_approval", id, src.Engine, map[string]any{"database": name})
	return nonce, nil
}

func (m *Module) CreateCatalog(ctx context.Context, id, name, nonce string) error {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return err
	}
	if err := validateCatalogName(src.Engine, name); err != nil {
		return err
	}
	if err := m.consumeApproval(ctx, "database.create_database", nonce,
		catalogApprovalArgs{ID: id, Name: name}); err != nil {
		return err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return err
	}
	defer s.Close()
	stmt := mysqlCreateSQL(name)
	if src.Engine == enginePostgres {
		stmt = pgCreateSQL(name)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(src.Engine, err)
	}
	m.audit(ctx, "database.create_database", id, src.Engine, map[string]any{"database": name})
	return nil
}

func (m *Module) DropCatalogApproval(ctx context.Context, id, name, confirm string) (string, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return "", err
	}
	if err := m.checkDropTarget(src, name); err != nil {
		return "", err
	}
	if strings.TrimSpace(confirm) != name {
		return "", coded(CodeConfirmInvalid, "confirm must equal the database name")
	}
	nonce, err := m.mintApproval(ctx, "database.drop_database", catalogApprovalArgs{ID: id, Name: name})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.drop_database_approval", id, src.Engine, map[string]any{"database": name})
	return nonce, nil
}

func (m *Module) DropCatalog(ctx context.Context, id, name, nonce string) error {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return err
	}
	if err := m.checkDropTarget(src, name); err != nil {
		return err
	}
	if err := m.consumeApproval(ctx, "database.drop_database", nonce,
		catalogApprovalArgs{ID: id, Name: name}); err != nil {
		return err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return err
	}
	defer s.Close()
	stmt := mysqlDropSQL(name)
	if src.Engine == enginePostgres {
		stmt = pgDropSQL(name)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return remoteError(src.Engine, err)
	}
	m.audit(ctx, "database.drop_database", id, src.Engine, map[string]any{"database": name})
	return nil
}

func (m *Module) checkDropTarget(src Source, name string) error {
	if err := validateCatalogName(src.Engine, name); err != nil {
		return err
	}
	if systemDatabase(src.Engine, name) {
		return coded(CodeCatalogInvalid, "system databases cannot be dropped")
	}
	if src.Database != "" && name == src.Database {
		return coded(CodePermission, "the registered source database cannot be dropped")
	}
	return nil
}
