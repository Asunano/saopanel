package agentcore

// P9-2 §3.1.1: the only proof this feature accepts — a real login. A stored
// admin DSN is written after this function returns nil and never before, so a
// wrong password is a skip (install hook) or a 422 (explicit action), not a
// broken management session the card claims is ready.
//
// The seam exists so the hook and the action are testable without an engine;
// the real implementations are one ping each. Errors are fixed text: a driver
// message can quote the host or the user, and the DSN must not leave here.
//
// No net/http import (lint-arch rule 10).

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"

	"saopanel/internal/core/databaserepo"
)

// databaseDSNVerifier is one login attempt. Tests replace it so no engine has
// to run for the hook's behaviour to be testable.
type databaseDSNVerifier func(ctx context.Context, engine databaserepo.Engine, dsn string) error

// databaseDSNVerifierSeam is the test seam, guarded like the account backend
// seam in api_db_users.go: two parallel tests must not swap each other's fake.
var databaseDSNVerifierSeam struct {
	mu sync.Mutex
	fn databaseDSNVerifier
}

func databaseDSNVerifierOverride() databaseDSNVerifier {
	databaseDSNVerifierSeam.mu.Lock()
	defer databaseDSNVerifierSeam.mu.Unlock()
	return databaseDSNVerifierSeam.fn
}

// setDatabaseDSNVerifier replaces the login check and returns the restore
// function. Tests only; production never calls it.
func setDatabaseDSNVerifier(fn databaseDSNVerifier) func() {
	databaseDSNVerifierSeam.mu.Lock()
	previous := databaseDSNVerifierSeam.fn
	databaseDSNVerifierSeam.fn = fn
	databaseDSNVerifierSeam.mu.Unlock()
	return func() {
		databaseDSNVerifierSeam.mu.Lock()
		databaseDSNVerifierSeam.fn = previous
		databaseDSNVerifierSeam.mu.Unlock()
	}
}

// verifyDatabaseAdminDSN performs the login. The error is fixed text: a driver
// message can quote the host or the user, and the DSN itself must never leave
// this function.
func verifyDatabaseAdminDSN(ctx context.Context, engine databaserepo.Engine, dsn string) error {
	if fn := databaseDSNVerifierOverride(); fn != nil {
		return fn(ctx, engine, dsn)
	}
	// databaseAdminVerifyTimeout (db_program_admin.go) is the same budget the
	// driver timeouts use, so a slow candidate is bounded once, not twice.
	ctx, cancel := context.WithTimeout(ctx, databaseAdminVerifyTimeout)
	defer cancel()
	switch engine {
	case databaserepo.EngineMariaDB:
		return verifyMariaDBAdminDSN(ctx, dsn)
	case databaserepo.EnginePostgreSQL:
		return verifyPostgresAdminDSN(ctx, dsn)
	default:
		return errors.New("the engine has no admin connection")
	}
}

// verifyMariaDBAdminDSN opens and pings one MariaDB connection.
func verifyMariaDBAdminDSN(ctx context.Context, dsn string) error {
	cfg, err := parseMariaDBDSN(dsn)
	if err != nil {
		return errors.New("the admin DSN is not a MariaDB connection string")
	}
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return errors.New("the MariaDB admin session could not be opened")
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return errors.New("the MariaDB admin connection was refused")
	}
	return nil
}

// verifyPostgresAdminDSN opens one PostgreSQL connection; a successful
// connection is the login, and closing it is the whole test.
func verifyPostgresAdminDSN(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("the PostgreSQL admin connection was refused")
	}
	_ = conn.Close(ctx)
	return nil
}

// validateDatabaseProgramDSN checks the shape a caller supplied before a login
// is attempted. It answers with fixed text, never the value.
func validateDatabaseProgramDSN(engine databaserepo.Engine, dsn string) error {
	switch engine {
	case databaserepo.EngineMariaDB:
		if _, err := parseMariaDBDSN(dsn); err != nil {
			return errors.New("dsn is not a MariaDB connection string")
		}
	case databaserepo.EnginePostgreSQL:
		if _, err := pgx.ParseConfig(dsn); err != nil {
			return errors.New("dsn is not a PostgreSQL connection string")
		}
	default:
		return errors.New("the program's engine has no admin connection")
	}
	return nil
}
