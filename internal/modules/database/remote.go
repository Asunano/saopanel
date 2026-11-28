package database

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const remoteConnectTimeout = 5 * time.Second

type remoteSession struct {
	engine   string
	db       *sql.DB
	conn     *sql.Conn
	begun    bool
	readOnly bool
	// mariaDB is cached after the first question: the two servers share a wire
	// protocol and disagree about several session variables.
	mariaDB *bool
}

func (s *remoteSession) Close() {
	if s == nil {
		return
	}
	if s.begun && s.conn != nil {
		_, _ = s.conn.ExecContext(context.Background(), "ROLLBACK")
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.db != nil {
		_ = s.db.Close()
	}
}

func (m *Module) probeRemote(ctx context.Context, spec remoteSpec) error {
	s, err := openRemoteSpec(ctx, spec)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := checkRemoteReadOnly(ctx, s); err != nil {
		return err
	}
	if err := checkRemotePermissions(ctx, s); err != nil {
		return err
	}
	var n int
	if err := s.conn.QueryRowContext(ctx, "SELECT 1").Scan(&n); err != nil {
		return remoteError(s.engine, err)
	}
	if n != 1 {
		return coded(CodeInternal, "database probe failed")
	}
	return nil
}

func (m *Module) openRemoteSource(ctx context.Context, src Source) (*remoteSession, error) {
	dsn, err := m.readSecret(src.ID)
	if err != nil {
		return nil, err
	}
	spec, err := parseRemoteDSN(src.Engine, dsn)
	if err != nil {
		return nil, err
	}
	return openRemoteSpec(ctx, spec)
}

func openRemoteSpec(ctx context.Context, spec remoteSpec) (*remoteSession, error) {
	return openRemoteSession(ctx, spec, true)
}

// openAdminSpec opens a writable session for database-level management. It is
// never used by schema/preview/query.
func openAdminSpec(ctx context.Context, spec remoteSpec) (*remoteSession, error) {
	return openRemoteSession(ctx, spec, false)
}

func openRemoteSession(ctx context.Context, spec remoteSpec, readOnly bool) (*remoteSession, error) {
	db, err := openRemoteDB(spec.engine, spec.secretDSN, readOnly)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, remoteError(spec.engine, err)
	}
	s := &remoteSession{engine: spec.engine, db: db, conn: conn, readOnly: readOnly}
	if readOnly {
		if err := startRemoteSession(ctx, s); err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

func openRemoteDB(engine, dsn string, readOnly bool) (*sql.DB, error) {
	var (
		db  *sql.DB
		err error
	)
	switch engine {
	case engineMySQL:
		var cfg *mysql.Config
		cfg, err = mysql.ParseDSN(normalizeMySQLDSN(dsn))
		if err != nil {
			return nil, coded(CodeDSNInvalid,
				"dsn is invalid: use mysql://user:pass@host:3306/dbname")
		}
		connectorDB, connectorErr := mysql.NewConnector(cfg)
		if connectorErr != nil {
			return nil, coded(CodeDSNInvalid, "dsn is invalid: "+connectorErr.Error())
		}
		db = sql.OpenDB(connectorDB)
	case enginePostgres:
		var cfg *pgx.ConnConfig
		cfg, err = pgx.ParseConfig(dsn)
		if err != nil {
			return nil, coded(CodeDSNInvalid, "dsn is invalid")
		}
		if cfg.RuntimeParams == nil {
			cfg.RuntimeParams = make(map[string]string)
		}
		if readOnly {
			cfg.RuntimeParams["default_transaction_read_only"] = "on"
			cfg.RuntimeParams["statement_timeout"] = "5000"
			cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "5000"
		} else {
			cfg.RuntimeParams["statement_timeout"] = "30000"
		}
		cfg.ConnectTimeout = remoteConnectTimeout
		db = stdlib.OpenDB(*cfg)
	default:
		return nil, coded(CodeEngine, "database engine is not supported")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

func startRemoteSession(ctx context.Context, s *remoteSession) error {
	begin := "START TRANSACTION READ ONLY"
	setup := []string{}
	if s.engine == engineMySQL {
		setup = append(setup, "SET SESSION TRANSACTION READ ONLY")
		// A statement timeout is part of the contract, and the variable is not
		// portable: MySQL calls it MAX_EXECUTION_TIME (milliseconds), MariaDB
		// max_statement_time (seconds). Asking for the wrong one fails the whole
		// registration with a generic database_error.
		if s.isMariaDB(ctx) {
			setup = append(setup, "SET SESSION max_statement_time=5")
		} else {
			setup = append(setup, "SET SESSION MAX_EXECUTION_TIME=5000")
		}
	} else {
		begin = "BEGIN READ ONLY"
	}
	for _, stmt := range setup {
		if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
			return remoteError(s.engine, err)
		}
	}
	if _, err := s.conn.ExecContext(ctx, begin); err != nil {
		return remoteError(s.engine, err)
	}
	s.begun = true
	return nil
}

func checkRemoteReadOnly(ctx context.Context, s *remoteSession) error {
	switch s.engine {
	case engineMySQL:
		// MySQL spells it @@session.transaction_read_only; MariaDB has no such
		// variable. Refusing a MariaDB server over a missing MySQL variable is
		// how registering the database this panel installs ended in database_error.
		// startRemoteSession has already run SET SESSION TRANSACTION READ ONLY,
		// which fails loudly on a server that cannot enforce it, so a missing
		// variable means "nothing to inspect", not "not read-only".
		var mode int
		err := s.conn.QueryRowContext(ctx, "SELECT @@session.transaction_read_only").Scan(&mode)
		if err != nil {
			err = s.conn.QueryRowContext(ctx, "SELECT @@tx_read_only").Scan(&mode)
		}
		switch {
		case err == nil && mode != 1:
			return coded(CodeReadOnly, "database session is not read-only")
		case err != nil && !isUnknownVariable(err):
			return remoteError(s.engine, err)
		}
	case enginePostgres:
		var mode string
		if err := s.conn.QueryRowContext(ctx, "SHOW transaction_read_only").Scan(&mode); err != nil {
			return remoteError(s.engine, err)
		}
		if !strings.EqualFold(strings.TrimSpace(mode), "on") {
			return coded(CodeReadOnly, "database transaction is not read-only")
		}
	}
	return nil
}

func checkRemotePermissions(ctx context.Context, s *remoteSession) error {
	switch s.engine {
	case engineMySQL:
		return checkMySQLPermissions(ctx, s)
	case enginePostgres:
		return checkPostgresPermissions(ctx, s)
	default:
		return coded(CodeEngine, "database engine is not supported")
	}
}

func checkMySQLPermissions(ctx context.Context, s *remoteSession) error {
	rows, err := s.conn.QueryContext(ctx, "SHOW GRANTS FOR CURRENT_USER")
	if err != nil {
		return remoteError(s.engine, err)
	}
	defer rows.Close()
	for rows.Next() {
		var grant string
		if err := rows.Scan(&grant); err != nil {
			return remoteError(s.engine, err)
		}
		if err := checkMySQLGrant(grant); err != nil {
			return err
		}
	}
	return remoteError(s.engine, rows.Err())
}

func checkPostgresPermissions(ctx context.Context, s *remoteSession) error {
	var super, createdb, createrole, replication, bypassrls bool
	err := s.conn.QueryRowContext(ctx, `SELECT rolsuper, rolcreatedb, rolcreaterole,
		rolreplication, rolbypassrls FROM pg_roles WHERE rolname = current_user`).
		Scan(&super, &createdb, &createrole, &replication, &bypassrls)
	if err != nil {
		return remoteError(s.engine, err)
	}
	if super || createdb || createrole || replication || bypassrls {
		return coded(CodePermission, "database role has administrative privileges")
	}
	var canCreate bool
	if err := s.conn.QueryRowContext(ctx,
		`SELECT has_database_privilege(current_database(), 'CREATE')`).Scan(&canCreate); err != nil {
		return remoteError(s.engine, err)
	}
	if canCreate {
		return coded(CodePermission, "database role can create objects")
	}
	var tableWrite bool
	if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = COALESCE(current_schema(), 'public')
		  AND c.relkind IN ('r','p')
		  AND (
			has_table_privilege(c.oid, 'INSERT') OR
			has_table_privilege(c.oid, 'UPDATE') OR
			has_table_privilege(c.oid, 'DELETE') OR
			has_table_privilege(c.oid, 'TRUNCATE') OR
			has_table_privilege(c.oid, 'REFERENCES') OR
			has_table_privilege(c.oid, 'TRIGGER')
		  )
	)`).Scan(&tableWrite); err != nil {
		return remoteError(s.engine, err)
	}
	if tableWrite {
		return coded(CodePermission, "database role has table write privileges")
	}
	return nil
}

func checkMySQLGrant(grant string) error {
	if strings.Contains(strings.ToUpper(grant), "GRANT OPTION") {
		return coded(CodePermission, "database account can grant privileges")
	}
	if i := strings.Index(strings.ToUpper(grant), " ON "); i >= 0 {
		grant = grant[:i]
	}
	upper := strings.ToUpper(grant)
	for _, word := range []string{
		"ALL PRIVILEGES", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER",
		"FILE", "SUPER", "RELOAD", "PROCESS", "SHUTDOWN",
		"REFERENCES", "INDEX", "LOCK TABLES", "TRIGGER", "EVENT", "EXECUTE",
	} {
		if strings.Contains(upper, word) {
			return coded(CodePermission, "database account has write or administrative privileges")
		}
	}
	return nil
}

func remoteError(engine string, err error) error {
	if err == nil {
		return nil
	}
	var codedErr interface{ Code() string }
	if errors.As(err, &codedErr) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return coded(CodeTimeout, "database operation timed out")
	}
	if engine == engineMySQL {
		if mapped := mysqlError(err); mapped != nil {
			return mapped
		}
	}
	if engine == enginePostgres {
		if mapped := postgresError(err); mapped != nil {
			return mapped
		}
	}
	if mapped := errorText(err); mapped != nil {
		return mapped
	}
	return coded(CodeInternal, "database operation failed")
}

func postgresError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return nil
	}
	switch pgErr.Code {
	case "28P01", "28000":
		return coded(CodeAuthFailed, "database authentication failed")
	case "42P04":
		return coded(CodeExists, "database already exists")
	case "42501":
		return coded(CodePermission, "database permission denied")
	case "42P01":
		return coded(CodeTableNotFound, "table not found")
	case "25006":
		return coded(CodeReadOnly, "the database is read-only")
	case "57014", "55P03":
		return coded(CodeTimeout, "database operation timed out")
	case "42601":
		return coded(CodeQueryDenied, "query was rejected")
	}
	if strings.HasPrefix(pgErr.Code, "08") {
		return coded(CodeUnreachable, "database is unreachable")
	}
	return nil
}

func errorText(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return coded(CodeTimeout, "database operation timed out")
		}
		return coded(CodeUnreachable, "database is unreachable")
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "deadline exceeded"):
		return coded(CodeTimeout, "database operation timed out")
	case strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "no such host"),
		strings.Contains(lower, "dial tcp"),
		strings.Contains(lower, "server closed the connection"):
		return coded(CodeUnreachable, "database is unreachable")
	case strings.Contains(lower, "access denied"):
		return coded(CodeAuthFailed, "database authentication failed")
	case strings.Contains(lower, "permission denied"):
		return coded(CodePermission, "database permission denied")
	case strings.Contains(lower, "read-only"), strings.Contains(lower, "readonly"):
		return coded(CodeReadOnly, "the database is read-only")
	default:
		return nil
	}
}
