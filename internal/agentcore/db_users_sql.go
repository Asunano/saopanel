package agentcore

// P4d-4: the closed sets and the statement builders of the account surface.
// Every value that reaches a builder has already passed one of the normalize
// helpers here; the quoting is still done as if it had not, so a future
// relaxation cannot become an injection.
//
// The allowlists are the agent's own contract. They were copied from the panel
// database module's users_sql.go before P7-3 deleted that module; agentcore may
// not import a module (lint-arch rule 5), and this is now the only copy.

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"saopanel/internal/core/databaserepo"
)

// databaseArgsErr wraps one fixed description; password content never enters
// one of these messages.
func databaseArgsErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errDatabaseArgs, fmt.Sprintf(format, args...))
}

// The closed sets of §9.4: a MariaDB account is 1-32 name characters on a
// bounded host, a PostgreSQL role is an unquoted identifier of at most 63
// bytes, and a schema name is the engine's own identifier shape.
var (
	mysqlUserRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	mysqlHostRE = regexp.MustCompile(`^[A-Za-z0-9._%:-]{1,255}$`)
	pgRoleRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	dbIdentRE   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	// Table names follow each engine's own identifier rules. MariaDB permits
	// dot, dash and dollar; PostgreSQL permits dollar and no leading digit.
	mysqlTableRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.$-]{0,63}$`)
	pgTableRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,62}$`)
)

// databaseGrantPrivileges is the only privilege set the API accepts on either
// engine: the four DML words the panel's database page offers. A wider set
// (CREATE, DROP, FILE, …) would turn a grant into DDL or host access.
var databaseGrantPrivileges = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
}

// normalizeDatabaseAccount validates an account for its engine and fills the
// MariaDB host default. PostgreSQL roles have no host, so a non-empty host there
// is a caller mistake rather than something to ignore.
func normalizeDatabaseAccount(engine databaserepo.Engine, user, host string) (string, string, error) {
	user = strings.TrimSpace(user)
	host = strings.TrimSpace(host)
	switch engine {
	case databaserepo.EngineMariaDB:
		if !mysqlUserRE.MatchString(user) {
			return "", "", databaseArgsErr(
				"user must be 1-32 characters of letters, digits, dot, underscore or dash")
		}
		if host == "" {
			host = "%"
		}
		if !mysqlHostRE.MatchString(host) {
			return "", "", databaseArgsErr("host is not a valid MariaDB account host")
		}
		return user, host, nil
	case databaserepo.EnginePostgreSQL:
		if !pgRoleRE.MatchString(user) {
			return "", "", databaseArgsErr(
				"user must be a PostgreSQL role name: a letter or underscore, then up to 62 of those or digits")
		}
		if strings.HasPrefix(strings.ToLower(user), "pg_") {
			return "", "", databaseArgsErr("role names beginning with pg_ are reserved")
		}
		if host != "" {
			return "", "", databaseArgsErr("a PostgreSQL role has no host part")
		}
		return user, "", nil
	default:
		return "", "", errDatabaseUnsupported
	}
}

// normalizeDatabaseSchema validates the target schema name for one engine.
func normalizeDatabaseSchema(engine databaserepo.Engine, database string) (string, error) {
	database = strings.TrimSpace(database)
	if database == "" {
		return "", databaseArgsErr("database is required")
	}
	switch engine {
	case databaserepo.EngineMariaDB:
		if !dbIdentRE.MatchString(database) {
			return "", databaseArgsErr(
				"database must be 1-64 letters, digits or underscores on MariaDB")
		}
	case databaserepo.EnginePostgreSQL:
		if !pgRoleRE.MatchString(database) {
			return "", databaseArgsErr("database is not a valid PostgreSQL name")
		}
	default:
		return "", errDatabaseUnsupported
	}
	if systemDatabaseName(engine, database) {
		return "", databaseArgsErr("privileges cannot be changed on a system database")
	}
	return database, nil
}

// normalizeDatabaseTable validates an optional table scope. Empty means the
// whole database and is returned as ""; a non-empty value follows the engine's
// identifier rules, so the grant string cannot become a second statement.
func normalizeDatabaseTable(engine databaserepo.Engine, table string) (string, error) {
	table = strings.TrimSpace(table)
	if table == "" {
		return "", nil
	}
	switch engine {
	case databaserepo.EngineMariaDB:
		if !mysqlTableRE.MatchString(table) {
			return "", databaseArgsErr("table is not a valid MariaDB table name")
		}
	case databaserepo.EnginePostgreSQL:
		if !pgTableRE.MatchString(table) {
			return "", databaseArgsErr("table is not a valid PostgreSQL table name")
		}
	default:
		return "", errDatabaseUnsupported
	}
	return table, nil
}

// systemDatabaseName is the set a grant may never target.
func systemDatabaseName(engine databaserepo.Engine, name string) bool {
	lower := strings.ToLower(name)
	if engine == databaserepo.EngineMariaDB {
		switch lower {
		case "mysql", "information_schema", "performance_schema", "sys":
			return true
		}
		return false
	}
	switch lower {
	case "postgres", "template0", "template1":
		return true
	}
	return false
}

// normalizeGrantPrivileges canonicalizes the request's words into the closed
// DML set. Order is sorted so two equivalent requests build one statement.
func normalizeGrantPrivileges(raw []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" || !databaseGrantPrivileges[p] {
			return nil, databaseArgsErr(
				"privileges must be a non-empty subset of select, insert, update, delete")
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, databaseArgsErr(
			"privileges must be a non-empty subset of select, insert, update, delete")
	}
	sort.Strings(out)
	return out, nil
}

// validateDatabasePassword enforces the panel's 8..256 byte bound. The message
// states the bound and never the value.
func validateDatabasePassword(password string) error {
	if len(password) < 8 || len(password) > 256 ||
		strings.ContainsRune(password, 0) || strings.ContainsAny(password, "\r\n") {
		return databaseArgsErr("password must be 8..256 bytes without NUL or newlines")
	}
	return nil
}

// protectedDatabaseUser names the accounts the packaged server and its panel
// run as. They are listed like any other account, but no write route may
// change or drop them: recovery depends on them existing.
func protectedDatabaseUser(user string) bool {
	lower := strings.ToLower(strings.TrimSpace(user))
	switch lower {
	case "root", "postgres", "mariadb.sys", "public", "saopanel", "mysql":
		return true
	}
	return strings.HasPrefix(lower, "mysql.")
}

// mysqlLiteral quotes a string literal for MariaDB/MySQL. The validated closed
// set cannot contain a quote, and the escaping is here anyway so a future
// relaxation cannot become an injection.
func mysqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''") + "'"
}

// mysqlIdent quotes an identifier with backticks.
func mysqlIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

// pgIdent quotes a PostgreSQL identifier.
func pgIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// pgLiteral quotes a PostgreSQL string literal.
func pgLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// mysqlAccountSQL is one quoted 'user'@'host' pair, the only shape MySQL
// accepts for an account in DDL.
func mysqlAccountSQL(user, host string) string {
	return mysqlLiteral(user) + "@" + mysqlLiteral(host)
}

// The MySQL statement builders. Each takes values that already passed
// normalizeDatabaseAccount / normalizeDatabaseSchema / normalizeGrantPrivileges.
func mysqlDatabaseUserListSQL() string {
	return `SELECT User, Host FROM mysql.user ORDER BY User, Host`
}

func mysqlShowGrantsSQL(user, host string) string {
	return "SHOW GRANTS FOR " + mysqlAccountSQL(user, host)
}

func mysqlCreateUserSQL(user, host, password string) string {
	return "CREATE USER " + mysqlAccountSQL(user, host) + " IDENTIFIED BY " + mysqlLiteral(password)
}

func mysqlDropUserSQL(user, host string) string {
	return "DROP USER " + mysqlAccountSQL(user, host)
}

func mysqlGrantSQL(user, host, database string, privileges []string) string {
	return "GRANT " + strings.Join(privileges, ", ") + " ON " + mysqlIdent(database) +
		".* TO " + mysqlAccountSQL(user, host)
}

// mysqlTableGrantSQL narrows one grant to a single table of database.
func mysqlTableGrantSQL(user, host, database, table string, privileges []string) string {
	return "GRANT " + strings.Join(privileges, ", ") + " ON " + mysqlIdent(database) +
		"." + mysqlIdent(table) + " TO " + mysqlAccountSQL(user, host)
}

func mysqlTableRevokeSQL(user, host, database, table string, privileges []string) string {
	return "REVOKE " + strings.Join(privileges, ", ") + " ON " + mysqlIdent(database) +
		"." + mysqlIdent(table) + " FROM " + mysqlAccountSQL(user, host)
}

func mysqlRevokeSQL(user, host, database string, privileges []string) string {
	return "REVOKE " + strings.Join(privileges, ", ") + " ON " + mysqlIdent(database) +
		".* FROM " + mysqlAccountSQL(user, host)
}

func mysqlPasswordSQL(user, host, password string) string {
	return "ALTER USER " + mysqlAccountSQL(user, host) + " IDENTIFIED BY " + mysqlLiteral(password)
}

// The PostgreSQL statement builders. A role has no host; object privileges
// exist only inside one database, so a grant opens that database (§9.4).
func pgDatabaseUserListSQL() string {
	return `SELECT rolname, rolsuper, rolcanlogin FROM pg_roles
		WHERE rolname !~ '^pg_' ORDER BY rolname`
}

// pgRoleGrantsSQL reads the role-level half only: attributes plus the roles it
// is a member of. Table privileges are intentionally not joined here; listing
// them would need one database per schema, and §9.4 allows the simplified view.
func pgRoleGrantsSQL() string {
	return `SELECT r.rolsuper, r.rolcreatedb, r.rolcreaterole, r.rolcanlogin, r.rolinherit,
		COALESCE((SELECT string_agg(g.rolname, ',' ORDER BY g.rolname)
			FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
			WHERE m.member = r.oid), '')
		FROM pg_roles r WHERE r.rolname = $1`
}

func pgCreateRoleSQL(user, password string) string {
	return "CREATE ROLE " + pgIdent(user) + " LOGIN PASSWORD " + pgLiteral(password)
}

func pgDropRoleSQL(user string) string { return "DROP ROLE " + pgIdent(user) }

func createSchemaSQL(engine databaserepo.Engine, name string) string {
	if engine == databaserepo.EnginePostgreSQL {
		return "CREATE DATABASE " + pgIdent(name)
	}
	return "CREATE DATABASE " + mysqlIdent(name)
}

func dropSchemaSQL(engine databaserepo.Engine, name string) string {
	if engine == databaserepo.EnginePostgreSQL {
		return "DROP DATABASE " + pgIdent(name)
	}
	return "DROP DATABASE " + mysqlIdent(name)
}

func pgDropOwnedSQL(user string) string { return "DROP OWNED BY " + pgIdent(user) }

func pgPasswordSQL(user, password string) string {
	return "ALTER ROLE " + pgIdent(user) + " PASSWORD " + pgLiteral(password)
}

// pgGrantSQL applies the same closed DML set to every table in the public
// schema of one database, which is what the panel's database page means by
// "grant on this database". A future table is covered by the default-privileges
// companion statement, not by this one.
func pgGrantSQL(user string, privileges []string, revoke bool) string {
	priv := strings.Join(privileges, ", ")
	if revoke {
		return "REVOKE " + priv + " ON ALL TABLES IN SCHEMA public FROM " + pgIdent(user)
	}
	return "GRANT " + priv + " ON ALL TABLES IN SCHEMA public TO " + pgIdent(user)
}

// pgTableGrantSQL applies the same closed set to one table in the database the
// admin session targets. PostgreSQL object privileges live per database, which
// pgExecInDatabase already selects.
func pgTableGrantSQL(user, table string, privileges []string, revoke bool) string {
	priv := strings.Join(privileges, ", ")
	if revoke {
		return "REVOKE " + priv + " ON TABLE " + pgIdent(table) + " FROM " + pgIdent(user)
	}
	return "GRANT " + priv + " ON TABLE " + pgIdent(table) + " TO " + pgIdent(user)
}

// pgDefaultPrivilegesSQL extends a grant to tables created later by this role.
// PostgreSQL scopes defaults by grantor, so this is the connected admin, which
// is also the role that creates tables for the panel.
func pgDefaultPrivilegesSQL(user string, privileges []string, revoke bool) string {
	priv := strings.Join(privileges, ", ")
	if revoke {
		return "ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE " + priv +
			" ON TABLES FROM " + pgIdent(user)
	}
	return "ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT " + priv +
		" ON TABLES TO " + pgIdent(user)
}

// classifyDatabaseUserError turns the engines' own account errors into the two
// sentinels the API has codes for; everything else stays wrapped for the agent
// log. create chooses which account error a duplicate/absent account means.
func classifyDatabaseUserError(create bool, err error) error {
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		switch myErr.Number {
		case 1396: // ER_CANNOT_USER: the account exists (create) or is absent (drop)
			return accountSentinel(create)
		case 1141: // ER_NONEXISTING_GRANT: SHOW GRANTS for an absent account
			return errDatabaseUserNotFound
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42710": // duplicate_object: role already exists
			return accountSentinel(create)
		case "42704": // undefined_object: role is absent
			return errDatabaseUserNotFound
		}
	}
	return fmt.Errorf("dbusers: engine rejected the statement: %w", err)
}

// accountSentinel picks the sentinel a 1396/42710 answers, depending on the
// statement that raised it.
func accountSentinel(create bool) error {
	if create {
		return errDatabaseUserExists
	}
	return errDatabaseUserNotFound
}

// databaseUserSecretError is classify for a statement that carried a password:
// the two account sentinels survive, and an unclassified driver failure becomes
// fixed text instead of the driver's, which can quote the failed SQL.
func databaseUserSecretError(op string, create bool, err error) error {
	classified := classifyDatabaseUserError(create, err)
	if errors.Is(classified, errDatabaseUserNotFound) || errors.Is(classified, errDatabaseUserExists) {
		return classified
	}
	return fmt.Errorf("dbusers: %s failed", op)
}
