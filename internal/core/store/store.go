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
	"time"

	_ "modernc.org/sqlite" // pure-Go driver: no CGO, arm64/armv7 cross builds
)

// DB is a thin wrapper around *sql.DB so callers cannot drift into ad-hoc
// pragma/pool settings.
type DB struct {
	sql  *sql.DB
	path string
}

// Open creates or opens the database at path, applies pending migrations and
// returns a ready handle.
func Open(ctx context.Context, path string) (*DB, error) {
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

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}

	d := &DB{sql: db, path: path}
	if err := migrate(ctx, db); err != nil {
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
