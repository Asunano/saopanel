package database

import (
	"context"
	"encoding/json"
	"strings"

	"saopanel/internal/core/approval"
)

type User struct {
	Name      string `json:"name"`
	Host      string `json:"host,omitempty"`
	Plugin    string `json:"plugin,omitempty"`
	Locked    bool   `json:"locked,omitempty"`
	CanLogin  bool   `json:"can_login,omitempty"`
	Super     bool   `json:"super,omitempty"`
	Protected bool   `json:"protected,omitempty"`
}

type UserList struct {
	Source Source `json:"source"`
	Users  []User `json:"users"`
}

type Grant struct {
	Scope     string `json:"scope"`
	Object    string `json:"object,omitempty"`
	Privilege string `json:"privilege,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

type GrantList struct {
	User   User    `json:"user"`
	Grants []Grant `json:"grants"`
}

type CatalogEntry struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	Current   bool   `json:"current"`
}

type CatalogList struct {
	Source    Source         `json:"source"`
	Databases []CatalogEntry `json:"databases"`
}

type userApprovalArgs struct {
	ID   string `json:"id"`
	User string `json:"user"`
	Host string `json:"host"`
}

type grantApprovalArgs struct {
	ID         string   `json:"id"`
	User       string   `json:"user"`
	Host       string   `json:"host"`
	Scope      string   `json:"scope"`
	Privileges []string `json:"privileges"`
}

type catalogApprovalArgs struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (m *Module) managedRemote(ctx context.Context, id string) (Source, error) {
	if err := requireAdmin(ctx); err != nil {
		return Source{}, err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if src.Engine == engineSQLite {
		return Source{}, coded(CodeManagementUnsupported,
			"SQLite has no users, grants or database files to manage")
	}
	return src, nil
}

func (m *Module) openAdminSession(ctx context.Context, src Source) (*remoteSession, error) {
	dsn, err := m.readAdminSecret(src.ID)
	if err != nil {
		return nil, err
	}
	spec, err := parseAdminDSN(src.Engine, dsn)
	if err != nil {
		return nil, err
	}
	s, err := openAdminSpec(ctx, spec)
	if err != nil {
		return nil, err
	}
	if src.Engine == engineMySQL {
		// A missing session knob must not make user/grant management
		// unavailable; the branch is the one place that knows both names.
		_, _ = s.conn.ExecContext(ctx, sessionTimeoutSQL(s.isMariaDB(ctx), 30))
	}
	return s, nil
}

func (m *Module) mintApproval(ctx context.Context, tool string, payload any) (string, error) {
	if m.deps.Approvals == nil {
		return "", coded(CodeApprovalRequired, "approvals are not wired")
	}
	raw, _ := json.Marshal(payload)
	a, err := m.deps.Approvals.Create(ctx, approval.Request{
		Tool: tool, ArgsHash: approval.HashArgs(tool, raw),
		Risk: "write", Actor: actor(ctx), Reason: tool,
	})
	if err != nil {
		return "", err
	}
	approved, err := m.deps.Approvals.Approve(ctx, a.ID, actor(ctx))
	if err != nil {
		return "", err
	}
	return approved.Nonce, nil
}

func (m *Module) consumeApproval(ctx context.Context, tool, nonce string, payload any) error {
	if m.deps.Approvals == nil {
		return coded(CodeApprovalRequired, "approvals are not wired")
	}
	raw, _ := json.Marshal(payload)
	if _, err := m.deps.Approvals.Consume(ctx, nonce, tool, approval.HashArgs(tool, raw)); err != nil {
		return coded(CodeApprovalRequired, "approval is required or invalid")
	}
	return nil
}

func (m *Module) ListUsers(ctx context.Context, id string) (UserList, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return UserList{}, err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return UserList{}, err
	}
	defer s.Close()
	users, err := queryUsers(ctx, s)
	if err != nil {
		return UserList{}, err
	}
	markProtectedUsers(users)
	m.audit(ctx, "database.users", src.ID, src.Engine, map[string]any{"users": len(users)})
	return UserList{Source: src, Users: users}, nil
}

// markProtectedUsers is the list-level half of protectedAccount: the UI needs
// to know which rows are system accounts before it can hide their actions.
func markProtectedUsers(users []User) {
	for i := range users {
		users[i].Protected = protectedAccount(users[i].Name)
	}
}

func queryUsers(ctx context.Context, s *remoteSession) ([]User, error) {
	if s.engine == enginePostgres {
		return queryPostgresUsers(ctx, s)
	}
	query, hasLocked := mysqlUsersQuery(s.isMariaDB(ctx))
	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u := User{CanLogin: true}
		var locked string
		dest := []any{&u.Name, &u.Host, &u.Plugin}
		if hasLocked {
			dest = append(dest, &locked)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, remoteError(s.engine, err)
		}
		u.Locked = strings.EqualFold(locked, "Y")
		out = append(out, u)
	}
	return out, remoteError(s.engine, rows.Err())
}

func queryPostgresUsers(ctx context.Context, s *remoteSession) ([]User, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT rolname, rolsuper, rolcanlogin
		FROM pg_roles WHERE rolname !~ '^pg_' ORDER BY rolname`)
	if err != nil {
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.Name, &u.Super, &u.CanLogin); err != nil {
			return nil, remoteError(s.engine, err)
		}
		out = append(out, u)
	}
	return out, remoteError(s.engine, rows.Err())
}

func (m *Module) UserGrants(ctx context.Context, id, user, host string) (GrantList, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return GrantList{}, err
	}
	if err := validateAccount(src.Engine, user, host); err != nil {
		return GrantList{}, err
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return GrantList{}, err
	}
	defer s.Close()
	grants, err := queryGrants(ctx, s, user, host)
	if err != nil {
		return GrantList{}, err
	}
	m.audit(ctx, "database.grants", src.ID, src.Engine, map[string]any{"user": user, "host": host})
	return GrantList{User: User{Name: user, Host: host, Protected: protectedAccount(user)}, Grants: grants}, nil
}

func queryGrants(ctx context.Context, s *remoteSession, user, host string) ([]Grant, error) {
	if s.engine == enginePostgres {
		return queryPostgresGrants(ctx, s, user)
	}
	rows, err := s.conn.QueryContext(ctx, "SHOW GRANTS FOR "+mysqlAccount(user, host))
	if err != nil {
		// 1141 is "no such grant defined for user", which SHOW GRANTS answers
		// for an account that does not exist. MariaDB and MySQL agree on the
		// number; without this it becomes a generic database_error.
		if mysqlErrno(err) == 1141 {
			return nil, coded(CodeUserNotFound, "no such account: "+user)
		}
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, remoteError(s.engine, err)
		}
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(line)), "GRANT USAGE ON *.*") &&
			!strings.Contains(strings.ToUpper(line), "GRANT OPTION") {
			continue
		}
		out = append(out, Grant{Scope: "raw", Raw: line})
	}
	return out, remoteError(s.engine, rows.Err())
}

func queryPostgresGrants(ctx context.Context, s *remoteSession, role string) ([]Grant, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT table_schema, table_name, privilege_type
		FROM information_schema.role_table_grants
		WHERE grantee = $1 ORDER BY 1, 2, 3`, role)
	if err != nil {
		return nil, remoteError(s.engine, err)
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var schema, table, priv string
		if err := rows.Scan(&schema, &table, &priv); err != nil {
			return nil, remoteError(s.engine, err)
		}
		out = append(out, Grant{Scope: "table", Object: schema + "." + table, Privilege: priv})
	}
	if err := rows.Err(); err != nil {
		return nil, remoteError(s.engine, err)
	}
	out = append(out, postgresSchemaGrants(ctx, s, role)...)
	return out, nil
}

func postgresSchemaGrants(ctx context.Context, s *remoteSession, role string) []Grant {
	rows, err := s.conn.QueryContext(ctx, `SELECT object_schema, privilege_type
		FROM information_schema.role_usage_grants
		WHERE grantee = $1 AND object_type = 'SCHEMA' ORDER BY 1, 2`, role)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var schema, priv string
		if rows.Scan(&schema, &priv) == nil {
			out = append(out, Grant{Scope: "schema", Object: schema, Privilege: priv})
		}
	}
	return out
}
