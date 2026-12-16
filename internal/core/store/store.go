// Package store owns the SQLite database: one file, one writer, WAL mode.
//
// SQLite allows concurrent readers but exactly one write transaction, so the
// pool is pinned to a single connection. Metric/audit writes will later fan in
// through a single-writer queue on top of this (01 §6); business code never
// issues INSERTs directly.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"saopanel/migrations"
	nodemigrations "saopanel/migrations/node"

	_ "modernc.org/sqlite" // pure-Go driver: no CGO, arm64/armv7 cross builds
)

// DB is a thin wrapper around *sql.DB so callers cannot drift into ad-hoc
// pragma/pool settings.
type DB struct {
	sql  *sql.DB
	path string
}

// Open creates or opens the panel database at path, applies pending migrations
// and returns a ready handle.
func Open(ctx context.Context, path string) (*DB, error) {
	return open(ctx, path, migrationSource{list: migrations.List, read: migrations.Read})
}

// OpenNode creates or opens the agent database at path (state/node.db). It uses
// the same DSN/pragmas as Open but the agent's own migrations and therefore its
// own schema_migrations table; the panel database is never touched.
//
// The file is tightened to 0600 and a state directory this call creates is
// 0700: the agent DB holds audit and idempotency rows that no other local user
// may read (plan 13 P1-7/A9). An existing parent directory keeps its mode — the
// panel's state/ is often 0750 and the agent must not narrow the panel's tree.
// Open (the panel DB) is deliberately unchanged.
func OpenNode(ctx context.Context, path string) (*DB, error) {
	if err := ensureNodeDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := open(ctx, path, migrationSource{list: nodemigrations.List, read: nodemigrations.Read})
	if err != nil {
		return nil, err
	}
	if err := secureNodeDB(path); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// nodeDBMode is the only mode the agent database may have: owner read/write.
const nodeDBMode = 0o600

// ensureNodeDir creates the parent of the agent DB when it is missing and
// refuses a path whose parent is not a directory. An existing directory is
// never re-chmodded: its mode belongs to whoever created it.
func ensureNodeDir(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	fi, err := os.Stat(dir)
	switch {
	case err == nil:
		if !fi.IsDir() {
			return fmt.Errorf("node db parent %s is not a directory", dir)
		}
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(dir, 0o700)
	default:
		return err
	}
}

// secureNodeDB sets the DB file to 0600, and any WAL sidecar already created
// with it. Sidecars appear lazily; a later one is caught on the next open.
func secureNodeDB(path string) error {
	if err := os.Chmod(path, nodeDBMode); err != nil {
		return fmt.Errorf("chmod node db: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			_ = os.Chmod(path+suffix, nodeDBMode)
		}
	}
	return nil
}

const (
	// openPingTimeout bounds the first connection, including WAL setup.
	openPingTimeout = 10 * time.Second
	// migrateTimeout bounds waiting for the cross-process migration lock and
	// one migration pass. A first boot applies every embedded migration (47 in
	// this checkout); a loser must be able to wait for the winner rather than
	// fail at ten seconds.
	migrateTimeout = 60 * time.Second
)

func open(ctx context.Context, path string, src migrationSource) (*DB, error) {
	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_pragma=cache_size(-1024)" // 1MB page cache, 1G machines first

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single writer discipline: serialise access instead of returning
	// SQLITE_BUSY to callers.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	// Serialise the whole first-open path, not just the DDL loop: two fresh
	// processes must not set WAL or inspect sqlite_master against a schema the
	// other is still creating. The lock is released once this handle is open;
	// runtime writes use SQLite's own locking.
	lockCtx, lockCancel := context.WithTimeout(ctx, migrateTimeout)
	lock, err := acquireMigrateLock(lockCtx, path+".migrate.lock")
	lockCancel()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("migration lock: %w", err)
	}
	defer lock.release()

	pingCtx, pingCancel := context.WithTimeout(ctx, openPingTimeout)
	defer pingCancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, err
	}

	migrateCtx, migrateCancel := context.WithTimeout(ctx, migrateTimeout)
	defer migrateCancel()
	d := &DB{sql: db, path: path}
	if err := migrate(migrateCtx, db, src); err != nil {
		db.Close()
		return nil, err
	}
	return d, nil
}

// Path returns the database file path.
func (d *DB) Path() string { return d.path }

// SQL exposes the handle for sqlc-generated queries.
func (d *DB) SQL() *sql.DB { return d.sql }

// Ping reports whether the database is reachable (used by /api/health).
func (d *DB) Ping(ctx context.Context) error { return d.sql.PingContext(ctx) }

// Close releases the handle.
func (d *DB) Close() error { return d.sql.Close() }
