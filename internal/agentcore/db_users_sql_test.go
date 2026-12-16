package agentcore

// P4d-4 statement-builder tests: no database is opened. The builders are pure,
// so the quoting, the closed sets and the error mapping can be pinned without a
// live MariaDB or PostgreSQL. The "escape anyway" cases use values the
// validators would refuse; that is the point — the quote must not disappear.

import (
	"errors"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"saopanel/internal/core/databaserepo"
)

func TestMySQLAccountBuildersEscape(t *testing.T) {
	// A quote in the password is legal (the bound is length and NUL/newline), so
	// the literal must double it; the user/host shapes cannot contain one, and
	// the account builder still escapes.
	if got, want := mysqlCreateUserSQL("app", "%", "p'w"), `CREATE USER 'app'@'%' IDENTIFIED BY 'p''w'`; got != want {
		t.Fatalf("create = %s, want %s", got, want)
	}
	if got, want := mysqlPasswordSQL("app", "%", `a\b'c`), `ALTER USER 'app'@'%' IDENTIFIED BY 'a\\b''c'`; got != want {
		t.Fatalf("password = %s, want %s", got, want)
	}
	if got, want := mysqlAccountSQL("we`ird", "h'ost"), `'we`+"`"+`ird'@'h''ost'`; got != want {
		t.Fatalf("account = %s, want %s", got, want)
	}
	if got, want := mysqlDropUserSQL("app", "localhost"), `DROP USER 'app'@'localhost'`; got != want {
		t.Fatalf("drop = %s, want %s", got, want)
	}
	if got, want := mysqlShowGrantsSQL("app", "%"), `SHOW GRANTS FOR 'app'@'%'`; got != want {
		t.Fatalf("show grants = %s, want %s", got, want)
	}
	if got, want := mysqlDatabaseUserListSQL(), `SELECT User, Host FROM mysql.user ORDER BY User, Host`; got != want {
		t.Fatalf("list = %s, want %s", got, want)
	}
}

func TestMySQLGrantBuilders(t *testing.T) {
	got := mysqlGrantSQL("app", "%", "app", []string{"INSERT", "SELECT"})
	want := "GRANT INSERT, SELECT ON `app`.* TO 'app'@'%'"
	if got != want {
		t.Fatalf("grant = %s, want %s", got, want)
	}
	got = mysqlRevokeSQL("app", "%", "app", []string{"DELETE"})
	want = "REVOKE DELETE ON `app`.* FROM 'app'@'%'"
	if got != want {
		t.Fatalf("revoke = %s, want %s", got, want)
	}
	// A backtick in the schema is refused by normalizeDatabaseSchema; the
	// builder doubles it anyway so identifier quoting cannot be escaped.
	if got := mysqlGrantSQL("app", "%", "ap`p", []string{"SELECT"}); !strings.Contains(got, "`ap``p`") {
		t.Fatalf("identifier not escaped: %s", got)
	}
}

func TestPostgresRoleBuildersEscape(t *testing.T) {
	if got, want := pgCreateRoleSQL("app", "p'w"), `CREATE ROLE "app" LOGIN PASSWORD 'p''w'`; got != want {
		t.Fatalf("create = %s, want %s", got, want)
	}
	if got, want := pgPasswordSQL("app", "p'w"), `ALTER ROLE "app" PASSWORD 'p''w'`; got != want {
		t.Fatalf("password = %s, want %s", got, want)
	}
	if got, want := pgDropRoleSQL("app"), `DROP ROLE "app"`; got != want {
		t.Fatalf("drop = %s, want %s", got, want)
	}
	if got := pgCreateRoleSQL(`a"b`, "secret-value"); !strings.Contains(got, `"a""b"`) ||
		strings.Contains(got, "a\\b") {
		t.Fatalf("role identifier not escaped: %s", got)
	}
	if !strings.Contains(pgRoleGrantsSQL(), "WHERE r.rolname = $1") {
		t.Fatalf("role grants query is not parameterized: %s", pgRoleGrantsSQL())
	}
	if !strings.Contains(pgDatabaseUserListSQL(), "FROM pg_roles") {
		t.Fatalf("user list does not read pg_roles: %s", pgDatabaseUserListSQL())
	}
}

func TestPostgresGrantBuilders(t *testing.T) {
	got := pgGrantSQL("app", []string{"INSERT", "SELECT"}, false)
	want := `GRANT INSERT, SELECT ON ALL TABLES IN SCHEMA public TO "app"`
	if got != want {
		t.Fatalf("grant = %s, want %s", got, want)
	}
	got = pgGrantSQL("app", []string{"SELECT"}, true)
	want = `REVOKE SELECT ON ALL TABLES IN SCHEMA public FROM "app"`
	if got != want {
		t.Fatalf("revoke = %s, want %s", got, want)
	}
	got = pgDefaultPrivilegesSQL("app", []string{"UPDATE"}, false)
	want = `ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT UPDATE ON TABLES TO "app"`
	if got != want {
		t.Fatalf("default grant = %s, want %s", got, want)
	}
	got = pgDefaultPrivilegesSQL("app", []string{"UPDATE"}, true)
	want = `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE UPDATE ON TABLES FROM "app"`
	if got != want {
		t.Fatalf("default revoke = %s, want %s", got, want)
	}
}

// TestNormalizeDatabaseAccount pins the closed account set and the MariaDB host
// default; PostgreSQL refuses a host rather than dropping it.
func TestNormalizeDatabaseAccount(t *testing.T) {
	user, host, err := normalizeDatabaseAccount(databaserepo.EngineMariaDB, "app-1", "")
	if err != nil || user != "app-1" || host != "%" {
		t.Fatalf("maria default host = %q/%q, %v", user, host, err)
	}
	if _, _, err := normalizeDatabaseAccount(databaserepo.EngineMariaDB, "", "%"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("empty maria user: %v", err)
	}
	if _, _, err := normalizeDatabaseAccount(databaserepo.EngineMariaDB, "app", "bad host"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("bad maria host: %v", err)
	}
	if _, _, err := normalizeDatabaseAccount(databaserepo.EnginePostgreSQL, "app", "%"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("pg accepted a host: %v", err)
	}
	if _, _, err := normalizeDatabaseAccount(databaserepo.EnginePostgreSQL, "pg_read", ""); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("pg reserved prefix accepted: %v", err)
	}
	if user, host, err := normalizeDatabaseAccount(databaserepo.EnginePostgreSQL, "app_1", ""); err != nil ||
		user != "app_1" || host != "" {
		t.Fatalf("pg account = %q/%q, %v", user, host, err)
	}
	if _, _, err := normalizeDatabaseAccount(databaserepo.EngineSQLite, "app", ""); !errors.Is(err, errDatabaseUnsupported) {
		t.Fatalf("sqlite account = %v", err)
	}
}

func TestNormalizeDatabaseSchema(t *testing.T) {
	if got, err := normalizeDatabaseSchema(databaserepo.EngineMariaDB, "app_1"); err != nil || got != "app_1" {
		t.Fatalf("maria schema = %q, %v", got, err)
	}
	if _, err := normalizeDatabaseSchema(databaserepo.EngineMariaDB, ""); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("empty schema: %v", err)
	}
	if _, err := normalizeDatabaseSchema(databaserepo.EngineMariaDB, "mysql"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("system schema accepted: %v", err)
	}
	if _, err := normalizeDatabaseSchema(databaserepo.EnginePostgreSQL, "template1"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("system template accepted: %v", err)
	}
	if _, err := normalizeDatabaseSchema(databaserepo.EnginePostgreSQL, "app;drop"); !errors.Is(err, errDatabaseArgs) {
		t.Fatalf("pg injection accepted: %v", err)
	}
}

func TestNormalizeGrantPrivileges(t *testing.T) {
	got, err := normalizeGrantPrivileges([]string{"select", "INSERT", "select", " update "})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"INSERT", "SELECT", "UPDATE"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	for _, raw := range [][]string{nil, {}, {"CREATE"}, {"select", "GRANT OPTION"}} {
		if _, err := normalizeGrantPrivileges(raw); !errors.Is(err, errDatabaseArgs) {
			t.Fatalf("privileges %v = %v, want args error", raw, err)
		}
	}
}

func TestValidateDatabasePasswordNeverEchoes(t *testing.T) {
	for _, good := range []string{"12345678", strings.Repeat("x", 256)} {
		if err := validateDatabasePassword(good); err != nil {
			t.Fatalf("password of %d bytes rejected: %v", len(good), err)
		}
	}
	for _, bad := range []string{"short", "line\nbreak", "nul\x00byte", strings.Repeat("x", 257)} {
		err := validateDatabasePassword(bad)
		if !errors.Is(err, errDatabaseArgs) {
			t.Fatalf("password %q = %v", bad, err)
		}
		if strings.Contains(err.Error(), bad) && len(bad) > 8 {
			t.Fatalf("validation message echoed the value: %v", err)
		}
	}
}

func TestProtectedDatabaseUser(t *testing.T) {
	for _, user := range []string{"root", "POSTGRES", "saopanel", "mysql.sys", "MariaDB.sys"} {
		if !protectedDatabaseUser(user) {
			t.Errorf("%q is not protected", user)
		}
	}
	for _, user := range []string{"app", "root_app", "mysqluser"} {
		if protectedDatabaseUser(user) {
			t.Errorf("%q is protected", user)
		}
	}
}

// TestClassifyDatabaseUserError pins the engine codes the routes map to 409/404.
func TestClassifyDatabaseUserError(t *testing.T) {
	if err := classifyDatabaseUserError(true, &mysql.MySQLError{Number: 1396}); !errors.Is(err, errDatabaseUserExists) {
		t.Fatalf("mysql 1396 create = %v", err)
	}
	if err := classifyDatabaseUserError(false, &mysql.MySQLError{Number: 1396}); !errors.Is(err, errDatabaseUserNotFound) {
		t.Fatalf("mysql 1396 drop = %v", err)
	}
	if err := classifyDatabaseUserError(false, &mysql.MySQLError{Number: 1141}); !errors.Is(err, errDatabaseUserNotFound) {
		t.Fatalf("mysql 1141 = %v", err)
	}
	if err := classifyDatabaseUserError(true, &pgconn.PgError{Code: "42710"}); !errors.Is(err, errDatabaseUserExists) {
		t.Fatalf("pg 42710 = %v", err)
	}
	if err := classifyDatabaseUserError(false, &pgconn.PgError{Code: "42704"}); !errors.Is(err, errDatabaseUserNotFound) {
		t.Fatalf("pg 42704 = %v", err)
	}
	if err := classifyDatabaseUserError(false, errors.New("dial tcp: refused")); err == nil ||
		errors.Is(err, errDatabaseUserNotFound) || errors.Is(err, errDatabaseUserExists) {
		t.Fatalf("transport error classified as an account error: %v", err)
	}
}

// TestOpenDatabaseUserBackendRefusesSQLite keeps SQLite away from a connection
// and makes a bad DSN a fixed error that cannot quote the credential.
func TestOpenDatabaseUserBackendRefusesSQLite(t *testing.T) {
	if _, err := openDatabaseUserBackend(databaserepo.EngineSQLite, "x"); !errors.Is(err, errDatabaseUnsupported) {
		t.Fatalf("sqlite open = %v", err)
	}
	_, err := openDatabaseUserBackend(databaserepo.EngineMariaDB, "not-a-dsn-secret-value")
	if err == nil {
		t.Fatal("a malformed DSN opened a backend")
	}
	if strings.Contains(err.Error(), "not-a-dsn-secret-value") {
		t.Fatalf("DSN echoed in error: %v", err)
	}
	_, err = openDatabaseUserBackend(databaserepo.EnginePostgreSQL, "postgres://app:topsecret@[bad")
	if err == nil {
		t.Fatal("a malformed PostgreSQL DSN opened a backend")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("PostgreSQL DSN echoed in error: %v", err)
	}
}

// TestDatabaseUserSecretErrorRedactsDriverText keeps a password out of a log
// line: MySQL's syntax error quotes the SQL fragment, so a password-bearing
// statement may only report fixed text.
func TestDatabaseUserSecretErrorRedactsDriverText(t *testing.T) {
	driver := &mysql.MySQLError{Number: 1064, Message: "near 'IDENTIFIED BY 'pw-topsecret'' at line 1"}
	err := databaseUserSecretError("change password", false, driver)
	if err == nil {
		t.Fatal("a driver failure was swallowed")
	}
	if strings.Contains(err.Error(), "pw-topsecret") {
		t.Fatalf("error echoed the driver text: %v", err)
	}
	if err := databaseUserSecretError("create user", true, &mysql.MySQLError{Number: 1396}); !errors.Is(err, errDatabaseUserExists) {
		t.Fatalf("account sentinel lost: %v", err)
	}
}

// TestTableGrantScope: a table name narrows the statement to one relation,
// while the same privilege set on the database keeps the .* form. The closed
// privilege set and the identifier check happen before the builder.
func TestTableGrantScope(t *testing.T) {
	got := mysqlTableGrantSQL("app", "%", "app", "orders", []string{"SELECT", "INSERT"})
	if !strings.Contains(got, "ON `app`.`orders` TO 'app'@'%'") {
		t.Fatalf("mysql table grant = %q", got)
	}
	got = mysqlTableRevokeSQL("app", "%", "app", "orders", []string{"SELECT"})
	if !strings.Contains(got, "ON `app`.`orders` FROM 'app'@'%'") {
		t.Fatalf("mysql table revoke = %q", got)
	}
	got = pgTableGrantSQL("app", "orders", []string{"SELECT"}, false)
	if got != `GRANT SELECT ON TABLE "orders" TO "app"` {
		t.Fatalf("pg table grant = %q", got)
	}
	if _, err := normalizeDatabaseTable(databaserepo.EngineMariaDB, "app.orders"); err != nil {
		t.Fatalf("dotted MariaDB table refused: %v", err)
	}
	if _, err := normalizeDatabaseTable(databaserepo.EnginePostgreSQL, "orders;drop"); err == nil {
		t.Fatal("a table name with a statement separator was accepted")
	}
	if table, err := normalizeDatabaseTable(databaserepo.EngineMariaDB, " "); err != nil || table != "" {
		t.Fatalf("empty table = %q err %v, want database scope", table, err)
	}
}
