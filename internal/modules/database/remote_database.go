package database

// Opening an administrative session against a specific database.

import (
	"context"
	"database/sql"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// openAdminDatabaseSpec opens a writable administrative session connected to
// one target database. MySQL grants can cross databases from any session, but
// PostgreSQL object grants and grant listings only see the connected database;
// that is why the server-first grant path never reuses the postgres session.
func openAdminDatabaseSpec(ctx context.Context, spec remoteSpec, database string) (*remoteSession, error) {
	return openRemoteSessionAt(ctx, spec, false, database)
}

func openRemoteDBAt(engine, dsn string, readOnly bool, database string) (*sql.DB, error) {
	if database != "" && hasDSNControl(database) {
		return nil, coded(CodeDSNInvalid, "database name contains control characters")
	}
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
		if database != "" {
			cfg.DBName = database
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
		if database != "" {
			cfg.Database = database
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
