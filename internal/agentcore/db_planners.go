package agentcore

// P9-2 M-4: the engine planners of the database dump executor. They read the
// registry row, resolve the stored credential and build the child payload; the
// executor's state machine stays in db_backup.go.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/protocol"
)

// engineRun builds the child payload for one engine. It is shared with the
// restore planner: a restore talks to the same server with the same credential
// and differs only in the verb and in the archive it reads.
func (d *databaseDumper) engineRun(srv databaserepo.Server, db databaserepo.Database,
	archive string) (*protocol.DatabaseRun, func(), error) {
	switch srv.Engine {
	case databaserepo.EngineMariaDB:
		return d.mariaDBRun(srv, db, archive)
	case databaserepo.EnginePostgreSQL:
		return d.postgresRun(srv, db, archive)
	case databaserepo.EngineSQLite:
		return d.sqliteRun(srv, db, archive)
	default:
		return nil, func() {}, fmt.Errorf(
			"database_dump: engine %q is not supported; this agent dumps sqlite, mariadb and postgresql",
			srv.Engine)
	}
}

// instanceRun builds the child payload for a whole engine instance. MariaDB
// uses the same dump client with --all-databases; PostgreSQL switches to
// pg_dumpall, which is the only client that includes roles and tablespaces.
func (d *databaseDumper) instanceRun(srv databaserepo.Server, archive string) (*protocol.DatabaseRun, func(), error) {
	switch srv.Engine {
	case databaserepo.EngineMariaDB:
		return d.mariaDBInstanceRun(srv, archive)
	case databaserepo.EnginePostgreSQL:
		return d.postgresInstanceRun(srv, archive)
	default:
		return nil, func() {}, fmt.Errorf(
			"%s: engine %q has no full-instance dump; this surface dumps MariaDB and PostgreSQL",
			databaseExportLabel, srv.Engine)
	}
}

// newServerRun is the full-instance counterpart of newRun: no schema, and
// AllDatabases set so the child builds the engine's whole-instance command.
func (d *databaseDumper) newServerRun(srv databaserepo.Server, archive, engine string) *protocol.DatabaseRun {
	return &protocol.DatabaseRun{
		SourceID: srv.ID, Engine: engine, Operation: "backup", AllDatabases: true,
		Archive: archive, Staging: archive + ".tmp",
		Prefix: databaseDumpPrefix, PublishUser: databaseDumpPublishUser,
	}
}

func (d *databaseDumper) newRun(srv databaserepo.Server, db databaserepo.Database,
	archive, engine string) *protocol.DatabaseRun {
	return &protocol.DatabaseRun{
		SourceID: srv.ID, Engine: engine, Operation: "backup",
		Database: db.Name, Archive: archive, Staging: archive + ".tmp",
		Prefix: databaseDumpPrefix, PublishUser: databaseDumpPublishUser,
	}
}

// mariaDBRun parses the stored DSN with the driver's own parser, stages the
// password for TCP and resolves the dump client. A unix socket needs no
// password file: the child authenticates by the OS identity of the job.
func (d *databaseDumper) mariaDBRun(srv databaserepo.Server, db databaserepo.Database,
	archive string) (*protocol.DatabaseRun, func(), error) {
	dsn, err := d.serverDSN(srv)
	if err != nil {
		return nil, func() {}, err
	}
	cfg, err := parseMariaDBDSN(dsn)
	if err != nil {
		return nil, func() {}, err
	}
	bin, err := d.firstTool("mariadb-dump", "mysqldump")
	if err != nil {
		return nil, func() {}, err
	}
	run := d.newRun(srv, db, archive, databaseDumpEngineMySQL)
	run.DumpBin, run.User, run.Database = bin, cfg.User, cfg.DBName
	if cfg.Net == "unix" {
		run.Socket = cfg.Addr
		return run, func() {}, nil
	}
	run.Host, run.Port = splitDatabaseAddr(cfg.Addr, "3306")
	return d.withPassword(run, cfg.Passwd)
}

// postgresRun parses the stored DSN with pgx and stages the password. A host
// that is an absolute path is pgx's unix-socket form and selects socket mode.
func (d *databaseDumper) postgresRun(srv databaserepo.Server, db databaserepo.Database,
	archive string) (*protocol.DatabaseRun, func(), error) {
	dsn, err := d.serverDSN(srv)
	if err != nil {
		return nil, func() {}, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, func() {}, errors.New(
			"database_dump: the stored DSN is not a PostgreSQL connection string")
	}
	bin, err := d.firstTool("pg_dump")
	if err != nil {
		return nil, func() {}, err
	}
	run := d.newRun(srv, db, archive, databaseDumpEnginePostgres)
	run.DumpBin, run.User, run.Database = bin, cfg.User, cfg.Database
	if strings.HasPrefix(cfg.Host, "/") {
		run.Socket = cfg.Host
		return run, func() {}, nil
	}
	run.Host, run.Port = cfg.Host, strconv.Itoa(int(cfg.Port))
	if run.Port == "0" {
		run.Port = "5432"
	}
	return d.withPassword(run, cfg.Password)
}

// mariaDBInstanceRun is mariaDBRun without a schema: --all-databases covers
// every database plus the mysql system schema, so no DBName is passed.
func (d *databaseDumper) mariaDBInstanceRun(srv databaserepo.Server, archive string) (*protocol.DatabaseRun, func(), error) {
	dsn, err := d.serverDSN(srv)
	if err != nil {
		return nil, func() {}, err
	}
	cfg, err := parseMariaDBDSN(dsn)
	if err != nil {
		return nil, func() {}, err
	}
	bin, err := d.firstTool("mariadb-dump", "mysqldump")
	if err != nil {
		return nil, func() {}, err
	}
	run := d.newServerRun(srv, archive, databaseDumpEngineMySQL)
	run.DumpBin, run.User = bin, cfg.User
	if cfg.Net == "unix" {
		run.Socket = cfg.Addr
		return run, func() {}, nil
	}
	run.Host, run.Port = splitDatabaseAddr(cfg.Addr, "3306")
	return d.withPassword(run, cfg.Passwd)
}

// postgresInstanceRun uses pg_dumpall, whose output includes the role and
// tablespace definitions pg_dump omits. The connection is the same stored DSN;
// only the database argument is absent because the dump covers all of them.
func (d *databaseDumper) postgresInstanceRun(srv databaserepo.Server, archive string) (*protocol.DatabaseRun, func(), error) {
	dsn, err := d.serverDSN(srv)
	if err != nil {
		return nil, func() {}, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, func() {}, errors.New(
			"database_dump: the stored DSN is not a PostgreSQL connection string")
	}
	bin, err := d.firstTool("pg_dumpall")
	if err != nil {
		return nil, func() {}, err
	}
	run := d.newServerRun(srv, archive, databaseDumpEnginePostgres)
	run.DumpBin, run.User = bin, cfg.User
	if strings.HasPrefix(cfg.Host, "/") {
		run.Socket = cfg.Host
		return run, func() {}, nil
	}
	run.Host, run.Port = cfg.Host, strconv.Itoa(int(cfg.Port))
	if run.Port == "0" {
		run.Port = "5432"
	}
	return d.withPassword(run, cfg.Password)
}

// sqliteRun needs no client binary: the shared child snapshots the file through
// SQLite itself. The source path comes from the stored DSN when there is one,
// else from the server's listen field (an absolute database file path).
func (d *databaseDumper) sqliteRun(srv databaserepo.Server, db databaserepo.Database,
	archive string) (*protocol.DatabaseRun, func(), error) {
	source, err := d.sqliteSource(srv)
	if err != nil {
		return nil, func() {}, err
	}
	run := d.newRun(srv, db, archive, databaseDumpEngineSQLite)
	run.SQLite = source
	return run, func() {}, nil
}
