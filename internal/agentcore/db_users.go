package agentcore

// P4d-4: accounts, grants and passwords live inside the engine, not in the
// agent database (agent-api §9.4, plan 16 P4d-4). This file is the SQL half:
// the backend interface, its two engine sessions and their error mapping;
// db_users_sql.go owns the closed sets and the statement builders, and
// api_db_users.go owns the HTTP half.
//
// No error here quotes the DSN, the password or the statement: a password only
// travels into a quoted literal built from already-validated pieces. net/http
// is deliberately absent (lint-arch rule 10 keeps transport and SQL apart).

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// databaseUserBackend is one registered server seen through its administrative
// session. Every call is a live engine read or write; the registry stores no
// user row, so there is nothing to cache and nothing to migrate.
// databaseSchemaBackend is the optional engine half of schema create/delete.
// A backend that only manages accounts does not implement it; the caller then
// keeps the registry row and leaves the engine untouched.
type databaseSchemaBackend interface {
	CreateSchema(ctx context.Context, name string) error
	DropSchema(ctx context.Context, name string) error
	Schema(ctx context.Context, name string) ([]agentapi.DatabaseTable, error)
}

type databaseUserBackend interface {
	ListUsers(ctx context.Context, database string) ([]agentapi.DatabaseUser, error)
	UserGrants(ctx context.Context, user, host, database string) ([]string, error)
	CreateUser(ctx context.Context, in agentapi.DatabaseUserCreate) (agentapi.DatabaseUser, error)
	DeleteUser(ctx context.Context, user, host string) error
	Grant(ctx context.Context, in agentapi.DatabaseGrantChange) error
	Revoke(ctx context.Context, in agentapi.DatabaseGrantChange) error
	SetPassword(ctx context.Context, user, host, password string) error
	// SetRootPassword changes the engine's superuser (root/postgres). It is
	// separate from SetPassword because the account is protected on every other
	// route: only the dedicated reset endpoint may touch it, and only behind the
	// destructive database.password approval.
	SetRootPassword(ctx context.Context, password string) error
	Close() error
}

// Typed failures the HTTP half turns into stable codes. The messages are fixed:
// a driver error is wrapped below them, never echoed.
var (
	errDatabaseUnsupported  = errors.New("dbusers: the engine has no users, grants or passwords")
	errDatabaseUserNotFound = errors.New("dbusers: no such account")
	errDatabaseUserExists   = errors.New("dbusers: the account already exists")
	errDatabaseArgs         = errors.New("dbusers: invalid argument")
)

// ListUsers reads the engine's own account catalogue. database is accepted for
// symmetry with the route's query parameter but is not needed by either engine:
// MariaDB accounts are server-wide and so are PostgreSQL roles.
func (b *sqlDatabaseUserBackend) ListUsers(ctx context.Context, database string) ([]agentapi.DatabaseUser, error) {
	if b.engine == databaserepo.EnginePostgreSQL {
		rows, err := b.db.QueryContext(ctx, pgDatabaseUserListSQL())
		if err != nil {
			return nil, b.wrap("list users", err)
		}
		defer rows.Close()
		items := make([]agentapi.DatabaseUser, 0, 16)
		for rows.Next() {
			var user agentapi.DatabaseUser
			var super, login bool
			if err := rows.Scan(&user.User, &super, &login); err != nil {
				return nil, b.wrap("list users", err)
			}
			user.Role = "role"
			if login {
				user.Role = "login"
			}
			if super {
				user.Role = "superuser"
			}
			items = append(items, user)
		}
		return items, b.wrap("list users", rows.Err())
	}
	rows, err := b.db.QueryContext(ctx, mysqlDatabaseUserListSQL())
	if err != nil {
		return nil, b.wrap("list users", err)
	}
	defer rows.Close()
	items := make([]agentapi.DatabaseUser, 0, 16)
	for rows.Next() {
		var user agentapi.DatabaseUser
		if err := rows.Scan(&user.User, &user.Host); err != nil {
			return nil, b.wrap("list users", err)
		}
		items = append(items, user)
	}
	return items, b.wrap("list users", rows.Err())
}

// UserGrants answers the account's grants. MariaDB returns the SHOW GRANTS
// lines verbatim; PostgreSQL returns the role attributes and memberships the
// simplified view exposes (§9.4).
func (b *sqlDatabaseUserBackend) UserGrants(ctx context.Context, user, host, database string) ([]string, error) {
	if b.engine == databaserepo.EnginePostgreSQL {
		return b.postgresGrants(ctx, user)
	}
	rows, err := b.db.QueryContext(ctx, mysqlShowGrantsSQL(user, host))
	if err != nil {
		if mysqlErrno(err) == 1141 {
			return nil, errDatabaseUserNotFound
		}
		return nil, b.wrap("read grants", err)
	}
	defer rows.Close()
	items := make([]string, 0, 8)
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, b.wrap("read grants", err)
		}
		// The implicit "GRANT USAGE ON *.*" means "no privilege"; showing it
		// would tell a reader the account has a grant it never received.
		upper := strings.ToUpper(strings.TrimSpace(line))
		if strings.HasPrefix(upper, "GRANT USAGE ON *.*") && !strings.Contains(upper, "GRANT OPTION") {
			continue
		}
		items = append(items, line)
	}
	return items, b.wrap("read grants", rows.Err())
}

// postgresGrants reads the one row pgRoleGrantsSQL returns. No row is the
// account that does not exist, which the API names as a 404.
func (b *sqlDatabaseUserBackend) postgresGrants(ctx context.Context, user string) ([]string, error) {
	var super, createdb, createrole, login, inherit bool
	var members string
	err := b.db.QueryRowContext(ctx, pgRoleGrantsSQL(), user).
		Scan(&super, &createdb, &createrole, &login, &inherit, &members)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errDatabaseUserNotFound
	}
	if err != nil {
		return nil, b.wrap("read grants", err)
	}
	attrs := []struct {
		on   bool
		name string
	}{{super, "SUPERUSER"}, {createdb, "CREATEDB"}, {createrole, "CREATEROLE"},
		{login, "LOGIN"}, {inherit, "INHERIT"}}
	items := make([]string, 0, len(attrs)+1)
	for _, a := range attrs {
		if a.on {
			items = append(items, a.name)
		}
	}
	for _, name := range strings.Split(members, ",") {
		if name = strings.TrimSpace(name); name != "" {
			items = append(items, "MEMBER OF "+name)
		}
	}
	return items, nil
}

// CreateUser creates the login and, when the request names a schema, grants the
// closed DML set there. A failed grant drops the account again, so a caller
// never gets a 201 for a user it cannot use.
func (b *sqlDatabaseUserBackend) CreateUser(ctx context.Context, in agentapi.DatabaseUserCreate) (agentapi.DatabaseUser, error) {
	user, host, err := normalizeDatabaseAccount(b.engine, in.User, in.Host)
	if err != nil {
		return agentapi.DatabaseUser{}, err
	}
	if err := validateDatabasePassword(in.Password); err != nil {
		return agentapi.DatabaseUser{}, err
	}
	database := ""
	if strings.TrimSpace(in.Database) != "" {
		if database, err = normalizeDatabaseSchema(b.engine, in.Database); err != nil {
			return agentapi.DatabaseUser{}, err
		}
	}
	created := agentapi.DatabaseUser{User: user, Host: host, Role: "login"}
	if b.engine == databaserepo.EnginePostgreSQL {
		if err := b.execSecret(ctx, pgCreateRoleSQL(user, in.Password), "create user", true); err != nil {
			return agentapi.DatabaseUser{}, err
		}
		if database == "" {
			return created, nil
		}
		privileges, _ := normalizeGrantPrivileges(defaultGrantPrivileges)
		if err := b.pgExecInDatabase(ctx, database, "create user",
			pgGrantSQL(user, privileges, false), pgDefaultPrivilegesSQL(user, privileges, false)); err != nil {
			_ = b.exec(ctx, pgDropRoleSQL(user), "create user rollback", false)
			return agentapi.DatabaseUser{}, err
		}
		return created, nil
	}
	if err := b.execSecret(ctx, mysqlCreateUserSQL(user, host, in.Password), "create user", true); err != nil {
		return agentapi.DatabaseUser{}, err
	}
	if database == "" {
		return created, nil
	}
	privileges, _ := normalizeGrantPrivileges(defaultGrantPrivileges)
	if err := b.exec(ctx, mysqlGrantSQL(user, host, database, privileges), "create user", false); err != nil {
		_ = b.exec(ctx, mysqlDropUserSQL(user, host), "create user rollback", false)
		return agentapi.DatabaseUser{}, err
	}
	return created, nil
}

// defaultGrantPrivileges is what a create-with-database grants: the four DML
// words, never DDL. normalizeGrantPrivileges cannot fail on this literal.
var defaultGrantPrivileges = []string{"select", "insert", "update", "delete"}

// DeleteUser drops the login. drop is the one statement the engines answer with
// "no such user", which becomes the route's 404.
func (b *sqlDatabaseUserBackend) DeleteUser(ctx context.Context, user, host string) error {
	user, host, err := normalizeDatabaseAccount(b.engine, user, host)
	if err != nil {
		return err
	}
	if b.engine == databaserepo.EnginePostgreSQL {
		// Default ACLs and table privileges are dependencies of the role;
		// PostgreSQL refuses DROP ROLE until they are gone. This connection is
		// scoped to the server's admin database, so objects owned in other
		// databases still need the operator's own cleanup.
		if err := b.exec(ctx, pgDropOwnedSQL(user), "delete user privileges", false); err != nil {
			return err
		}
		return b.exec(ctx, pgDropRoleSQL(user), "delete user", false)
	}
	return b.exec(ctx, mysqlDropUserSQL(user, host), "delete user", false)
}

// Grant applies the request's privilege set on one schema.
func (b *sqlDatabaseUserBackend) Grant(ctx context.Context, in agentapi.DatabaseGrantChange) error {
	user, host, database, table, privileges, err := b.grantArgs(in)
	if err != nil {
		return err
	}
	if b.engine == databaserepo.EnginePostgreSQL {
		if table != "" {
			return b.pgExecInDatabase(ctx, database, "grant",
				pgTableGrantSQL(user, table, privileges, false))
		}
		return b.pgExecInDatabase(ctx, database, "grant",
			pgGrantSQL(user, privileges, false), pgDefaultPrivilegesSQL(user, privileges, false))
	}
	if table != "" {
		return b.exec(ctx, mysqlTableGrantSQL(user, host, database, table, privileges), "grant", false)
	}
	return b.exec(ctx, mysqlGrantSQL(user, host, database, privileges), "grant", false)
}

// Revoke removes the same privilege set; the caller already confirmed the
// account and database in the approval gate.
func (b *sqlDatabaseUserBackend) Revoke(ctx context.Context, in agentapi.DatabaseGrantChange) error {
	user, host, database, table, privileges, err := b.grantArgs(in)
	if err != nil {
		return err
	}
	if b.engine == databaserepo.EnginePostgreSQL {
		if table != "" {
			return b.pgExecInDatabase(ctx, database, "revoke",
				pgTableGrantSQL(user, table, privileges, true))
		}
		return b.pgExecInDatabase(ctx, database, "revoke",
			pgGrantSQL(user, privileges, true), pgDefaultPrivilegesSQL(user, privileges, true))
	}
	if table != "" {
		return b.exec(ctx, mysqlTableRevokeSQL(user, host, database, table, privileges), "revoke", false)
	}
	return b.exec(ctx, mysqlRevokeSQL(user, host, database, privileges), "revoke", false)
}

// openDatabaseUserBackend opens the administrative session. SQLite is refused
// before a connection is attempted: it has no users at all.
func openDatabaseUserBackend(engine databaserepo.Engine, dsn string) (databaseUserBackend, error) {
	switch engine {
	case databaserepo.EngineMariaDB:
		cfg, err := parseMariaDBDSN(dsn)
		if err != nil {
			return nil, err
		}
		db, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			return nil, errors.New("dbusers: cannot open the MariaDB session")
		}
		return &sqlDatabaseUserBackend{engine: engine, db: db}, nil
	case databaserepo.EnginePostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, errors.New("dbusers: the stored DSN is not a PostgreSQL connection string")
		}
		return &sqlDatabaseUserBackend{engine: engine, db: stdlib.OpenDB(*cfg), pg: cfg}, nil
	default:
		return nil, errDatabaseUnsupported
	}
}

// sqlDatabaseUserBackend is one engine session. pg is kept so a grant can open
// the target database: PostgreSQL object privileges are per database.
type sqlDatabaseUserBackend struct {
	engine databaserepo.Engine
	db     *sql.DB
	pg     *pgx.ConnConfig
}

// Close releases the pool.
func (b *sqlDatabaseUserBackend) Close() error {
	if b == nil || b.db == nil {
		return nil
	}
	return b.db.Close()
}
