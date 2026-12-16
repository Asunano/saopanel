package agentcore

// The argument validation and password half of the account backend. They live
// apart from db_users.go to keep both files inside the architecture line
// budget; the session type and its error mapping stay in that file.

import (
	"context"
	"errors"
	"fmt"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/stdlib"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// SetPassword changes the login's password. The password appears in the quoted
// literal of one statement and nowhere else.
func (b *sqlDatabaseUserBackend) SetPassword(ctx context.Context, user, host, password string) error {
	user, host, err := normalizeDatabaseAccount(b.engine, user, host)
	if err != nil {
		return err
	}
	if err := validateDatabasePassword(password); err != nil {
		return err
	}
	if b.engine == databaserepo.EnginePostgreSQL {
		return b.execSecret(ctx, pgPasswordSQL(user, password), "change password", false)
	}
	return b.execSecret(ctx, mysqlPasswordSQL(user, host, password), "change password", false)
}

// grantArgs validates the fields a grant route carries. account+host is one
// pair on both engines (host empty on PostgreSQL); table is optional and empty
// means the whole database.
func (b *sqlDatabaseUserBackend) grantArgs(in agentapi.DatabaseGrantChange) (string, string, string, string, []string, error) {
	user, host, err := normalizeDatabaseAccount(b.engine, in.User, in.Host)
	if err != nil {
		return "", "", "", "", nil, err
	}
	database, err := normalizeDatabaseSchema(b.engine, in.Database)
	if err != nil {
		return "", "", "", "", nil, err
	}
	table, err := normalizeDatabaseTable(b.engine, in.Table)
	if err != nil {
		return "", "", "", "", nil, err
	}
	privileges, err := normalizeGrantPrivileges(in.Privileges)
	if err != nil {
		return "", "", "", "", nil, err
	}
	return user, host, database, table, privileges, nil
}

// exec runs one non-secret statement and classifies its failure. create chooses
// which account error a duplicate/absent account means.
func (b *sqlDatabaseUserBackend) exec(ctx context.Context, stmt, op string, create bool) error {
	if _, err := b.db.ExecContext(ctx, stmt); err != nil {
		return classifyDatabaseUserError(create, err)
	}
	return nil
}

// execSecret is exec for a statement whose text carries a password. The driver
// text is dropped even on an unknown failure: MySQL's syntax error quotes the
// SQL fragment, which is the credential.
func (b *sqlDatabaseUserBackend) execSecret(ctx context.Context, stmt, op string, create bool) error {
	if _, err := b.db.ExecContext(ctx, stmt); err != nil {
		return databaseUserSecretError(op, create, err)
	}
	return nil
}

// wrap adds the operation to a read failure without echoing a statement.
func (b *sqlDatabaseUserBackend) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("dbusers: %s: %w", op, err)
}

// mysqlErrno reports the driver's error number, or 0 for another error type.
func mysqlErrno(err error) uint16 {
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number
	}
	return 0
}

// pgExecInDatabase opens one short session on the target database and runs the
// statements in order. PostgreSQL object privileges are per database, so the
// admin connection to the maintenance database cannot apply them.
func (b *sqlDatabaseUserBackend) pgExecInDatabase(ctx context.Context, database, op string, stmts ...string) error {
	cfg := *b.pg
	cfg.Database = database
	db := stdlib.OpenDB(cfg)
	defer db.Close()
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return classifyDatabaseUserError(false, err)
		}
	}
	return nil
}
