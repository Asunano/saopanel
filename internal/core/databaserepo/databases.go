package databaserepo

// sp_databases: one schema on one server. A row is the node's record of what it
// created or observed; the engine's own catalog is the authority on whether the
// schema exists, and this table is the API's address for it.
//
// There is no update path in P4d-1. Renaming or reconfiguring a schema is a
// DDL write with its own approval contract, and when it arrives it must move
// resource_version by one (agent-api §7.6); until then a created row keeps the
// 1 it was written with.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Database is one sp_databases row.
//
// NodeID is deliberately absent: the column is repository-owned (one agent per
// node database). ResourceVersion is the concurrency version behind the row's
// display ETag; it is not a write precondition for children, which use the
// parent server's If-Match (agent-api §7.7).
//
// Purpose is a free-form operator note; Charset is the declared character set
// and may be empty when the engine default was used.
type Database struct {
	ID              string
	ServerID        string
	Name            string
	Charset         string
	Purpose         string
	ResourceVersion int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// databaseColumns is the SELECT list of one row, node_id excluded on purpose:
// Database does not expose ownership. scanDatabase must match this list.
const databaseColumns = `id, server_id, name, charset, purpose,
	resource_version, created_at, updated_at`

// scanDatabase reads one row in databaseColumns order.
func scanDatabase(row scanner) (Database, error) {
	var (
		db      Database
		created int64
		updated int64
	)
	if err := row.Scan(&db.ID, &db.ServerID, &db.Name, &db.Charset, &db.Purpose,
		&db.ResourceVersion, &created, &updated); err != nil {
		return Database{}, err
	}
	db.CreatedAt = millis(created)
	db.UpdatedAt = millis(updated)
	return db, nil
}

// getDatabase is the shared read. Both handles it is used with (the pool and a
// transaction) satisfy queryer.
func getDatabase(ctx context.Context, q queryer, id string) (Database, error) {
	db, err := scanDatabase(q.QueryRowContext(ctx,
		`SELECT `+databaseColumns+` FROM sp_databases WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Database{}, fmt.Errorf("database %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Database{}, fmt.Errorf("get database %s: %w", id, err)
	}
	return db, nil
}

// GetDatabase returns one schema row or wraps ErrNotFound.
func (r *Repo) GetDatabase(ctx context.Context, id string) (Database, error) {
	return getDatabase(ctx, r.db, id)
}

// ListDatabases returns one server's schemas, ordered by name with the id as the
// stable tie-break. The result is never nil, so an empty server encodes as []
// rather than null.
func (r *Repo) ListDatabases(ctx context.Context, serverID string) ([]Database, error) {
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return nil, errors.New("databaserepo: list databases: server id is required")
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+databaseColumns+` FROM sp_databases
		  WHERE server_id = ? ORDER BY name, id`, serverID)
	if err != nil {
		return nil, fmt.Errorf("list databases of %s: %w", serverID, err)
	}
	defer rows.Close()

	out := make([]Database, 0, 8)
	for rows.Next() {
		db, err := scanDatabase(rows)
		if err != nil {
			return nil, fmt.Errorf("list databases of %s: %w", serverID, err)
		}
		out = append(out, db)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list databases of %s: %w", serverID, err)
	}
	return out, nil
}

// CreateDatabase inserts one schema row and returns the stored row.
//
// Repository-owned fields: node_id, ResourceVersion (always 1), CreatedAt and
// UpdatedAt. ID, server id and name are required. The schema has no foreign
// key, so this does not prove the server exists: the service layer resolves the
// server first, and the unique key below is what makes two rows for one name
// on one server impossible.
//
// A duplicate id or a name already used on that server is ErrExists, not a
// second row and not an upsert.
func (r *Repo) CreateDatabase(ctx context.Context, db Database) (Database, error) {
	db, err := normalizeDatabase(db)
	if err != nil {
		return Database{}, err
	}
	now := r.nowMillis()
	db.ResourceVersion = 1
	db.CreatedAt = millis(now)
	db.UpdatedAt = db.CreatedAt

	_, err = r.db.ExecContext(ctx, `INSERT INTO sp_databases
			(id, node_id, server_id, name, charset, purpose,
			 resource_version, created_at, updated_at)
		VALUES (?,?,?,?,?,?,1,?,?)`,
		db.ID, r.nodeID, db.ServerID, db.Name, db.Charset, db.Purpose, now, now)
	if err != nil {
		return Database{}, fmt.Errorf("create database %s: %w", db.ID, classifyWrite(err))
	}
	return db, nil
}

// DeleteDatabase removes the schema row and nothing else. Its backups stay: a
// retained dump is still a file the API can list and download, and this layer
// does not cascade. A repeated DELETE is ErrNotFound so the API can answer 404.
func (r *Repo) DeleteDatabase(ctx context.Context, id string) error {
	if err := validID("database", strings.TrimSpace(id)); err != nil {
		return err
	}
	return execOne(ctx, r.db, "delete database", id,
		`DELETE FROM sp_databases WHERE id = ?`, id)
}

// DeleteDatabaseWithVersion removes one schema row guarded by its parent
// server's resource_version (agent-api §7.7): a database row's own ETag is a
// display/conditional-GET validator, and the write precondition of every child
// write is the parent server's If-Match. The check and the delete run in one
// transaction, so a server write that lands in between cannot be ignored.
//
// An unknown database, or one that belongs to another server, is ErrNotFound; an
// unknown parent is ErrNotFound as well, and the caller names the missing kind.
// A parent that is still there at another version is ErrVersionConflict, with
// the child row intact.
func (r *Repo) DeleteDatabaseWithVersion(ctx context.Context, id, serverID string, expected int) error {
	id = strings.TrimSpace(id)
	if err := validID("database", id); err != nil {
		return err
	}
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return fmt.Errorf("databaserepo: delete database %s: server id is required", id)
	}
	if err := requireVersion("delete database", id, expected); err != nil {
		return err
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		server, err := getServer(ctx, tx, serverID)
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("database %s has no parent server %s: %w", id, serverID, ErrParentNotFound)
		}
		if err != nil {
			return err
		}
		if server.ResourceVersion != expected {
			return fmt.Errorf("delete database %s: %w", id, ErrVersionConflict)
		}
		return execOne(ctx, tx, "delete database", id,
			`DELETE FROM sp_databases WHERE id = ? AND server_id = ?`, id, serverID)
	})
}

// normalizeDatabase trims the textual fields and enforces what a row must say.
func normalizeDatabase(db Database) (Database, error) {
	db.ID = strings.TrimSpace(db.ID)
	if err := validID("database", db.ID); err != nil {
		return Database{}, err
	}
	db.ServerID = strings.TrimSpace(db.ServerID)
	if db.ServerID == "" {
		return Database{}, fmt.Errorf("databaserepo: database %s: server id is required", db.ID)
	}
	db.Name = strings.TrimSpace(db.Name)
	if err := requireName("database", db.ID, "name", db.Name); err != nil {
		return Database{}, err
	}
	db.Charset = strings.TrimSpace(db.Charset)
	db.Purpose = strings.TrimSpace(db.Purpose)
	return db, nil
}
