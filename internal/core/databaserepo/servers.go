package databaserepo

// sp_database_servers: one engine instance the node manages, has adopted, or
// may only read. This file owns the row shape and the server lifecycle; the
// child rows live in databases.go and backups.go.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Engine is the database engine of a server. The set is closed: a node can
// manage or adopt these three and nothing else, so an unknown string is a bug
// rather than a future engine. The panel spells two of them differently
// ("mysql"/"postgres"); the node registry uses the engine's own name
// (mariadb/postgresql) and a service that speaks the panel's spelling maps it
// before it gets here.
type Engine string

const (
	// EngineMariaDB is MariaDB (the MySQL protocol family the panel installs).
	EngineMariaDB Engine = "mariadb"
	// EnginePostgreSQL is PostgreSQL.
	EnginePostgreSQL Engine = "postgresql"
	// EngineSQLite is a file-backed SQLite database; it has no server process,
	// but it is still one registered source with its own child schemas.
	EngineSQLite Engine = "sqlite"
)

// Valid reports whether e is a documented engine. The column has no CHECK
// constraint, so this is the only place the closed set is enforced.
func (e Engine) Valid() bool {
	switch e {
	case EngineMariaDB, EnginePostgreSQL, EngineSQLite:
		return true
	default:
		return false
	}
}

// ManagementMode says how far the node may go on a server. It is a fact about
// the instance, not a permission the repository enforces: a readonly server's
// DDL is refused by the service layer, while the row still records what the
// operator chose.
type ManagementMode string

const (
	// ManagementManaged is an instance the node installed and owns.
	ManagementManaged ManagementMode = "managed"
	// ManagementAdopted is an existing instance the operator handed over.
	ManagementAdopted ManagementMode = "adopted"
	// ManagementReadonly is reachable for catalog reads and never written.
	ManagementReadonly ManagementMode = "readonly"
)

// Valid reports whether m is a documented management mode.
func (m ManagementMode) Valid() bool {
	switch m {
	case ManagementManaged, ManagementAdopted, ManagementReadonly:
		return true
	default:
		return false
	}
}

// Server is one sp_database_servers row.
//
// NodeID is deliberately absent: a node database belongs to exactly one agent,
// so the column is repository-owned and a caller cannot choose it.
//
// Version is the engine version (API `engine_version`), never a counter.
// ResourceVersion is the concurrency version (API `version`, the ETag number):
// CreateServer writes 1 and UpdateServer moves it by one.
//
// SecretRef is the agent-local file that holds the admin DSN, or empty when the
// engine needs none (a managed server authenticates over a group-protected unix
// socket). It is a reference, never the secret itself.
type Server struct {
	ID              string
	Engine          Engine
	Name            string
	Listen          string
	ManagementMode  ManagementMode
	Version         string
	SecretRef       string
	ResourceVersion int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// serverColumns is the SELECT list of one row. node_id is deliberately absent:
// Server does not expose ownership, so a row can never be handed to a caller as
// if another node's id were an input. scanServer must match this list.
const serverColumns = `id, engine, name, listen, management_mode, version,
	secret_ref, resource_version, created_at, updated_at`

// scanServer reads one row in serverColumns order.
func scanServer(row scanner) (Server, error) {
	var (
		srv     Server
		engine  string
		mode    string
		created int64
		updated int64
	)
	if err := row.Scan(&srv.ID, &engine, &srv.Name, &srv.Listen, &mode,
		&srv.Version, &srv.SecretRef, &srv.ResourceVersion, &created, &updated); err != nil {
		return Server{}, err
	}
	srv.Engine = Engine(engine)
	srv.ManagementMode = ManagementMode(mode)
	srv.CreatedAt = millis(created)
	srv.UpdatedAt = millis(updated)
	return srv, nil
}

// getServer is the shared read. Both handles it is used with (the pool and a
// transaction) satisfy queryer.
func getServer(ctx context.Context, q queryer, id string) (Server, error) {
	srv, err := scanServer(q.QueryRowContext(ctx,
		`SELECT `+serverColumns+` FROM sp_database_servers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Server{}, fmt.Errorf("database server %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Server{}, fmt.Errorf("get database server %s: %w", id, err)
	}
	return srv, nil
}

// Get returns one server or wraps ErrNotFound.
func (r *Repo) GetServer(ctx context.Context, id string) (Server, error) {
	return getServer(ctx, r.db, id)
}

// ListServers returns every server, in creation order with the id as the stable
// tie-break. A registry is a small set, not a paginated history, so there is no
// limit argument. The result is never nil, so an empty registry encodes as []
// rather than null.
func (r *Repo) ListServers(ctx context.Context) ([]Server, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+serverColumns+` FROM sp_database_servers ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list database servers: %w", err)
	}
	defer rows.Close()

	out := make([]Server, 0, 4)
	for rows.Next() {
		srv, err := scanServer(rows)
		if err != nil {
			return nil, fmt.Errorf("list database servers: %w", err)
		}
		out = append(out, srv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list database servers: %w", err)
	}
	return out, nil
}

// CreateServer inserts one server and returns the stored row.
//
// Repository-owned fields: node_id, ResourceVersion (always 1: a fresh resource
// has no earlier version a client could hold), CreatedAt and UpdatedAt. The
// caller supplies the definition; ID, engine, name and management mode are
// required, and a secret_ref that looks like a DSN is refused.
//
// A duplicate id is ErrExists, not an upsert: registering a server twice must
// not silently replace the row an operator is looking at.
func (r *Repo) CreateServer(ctx context.Context, srv Server) (Server, error) {
	srv, err := normalizeServer(srv)
	if err != nil {
		return Server{}, err
	}
	now := r.nowMillis()
	srv.ResourceVersion = 1
	srv.CreatedAt = millis(now)
	srv.UpdatedAt = srv.CreatedAt

	_, err = r.db.ExecContext(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, name, listen, management_mode, version,
			 secret_ref, resource_version, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,1,?,?)`,
		srv.ID, r.nodeID, string(srv.Engine), srv.Name, srv.Listen,
		string(srv.ManagementMode), srv.Version, srv.SecretRef, now, now)
	if err != nil {
		return Server{}, fmt.Errorf("create database server %s: %w",
			srv.ID, classifyWrite(err))
	}
	return srv, nil
}

// UpdateServer replaces the definition of an existing server and moves
// resource_version by exactly one. It is the unconditional form; the API's PUT
// uses UpdateServerWithVersion, which adds the If-Match guard of §7.3.
//
// It touches engine, name, listen, management_mode, version and secret_ref.
// CreatedAt, the id and node_id are not caller-owned; node_id is restamped with
// this Repo's id, which cannot differ in a single-node database. The version
// moves even when the body is identical: a client that retried has still
// performed an observable write. An unknown id is ErrNotFound and the row
// count is unchanged.
func (r *Repo) UpdateServer(ctx context.Context, srv Server) (Server, error) {
	return r.updateServer(ctx, srv, nil)
}

// UpdateServerWithVersion is UpdateServer guarded by the client's If-Match.
// The row changes only when it is still at expected, so two writers holding the
// same version cannot both win: the second gets ErrVersionConflict with nothing
// written. An id that is absent is still ErrNotFound, which is what a
// conditional PUT of an unknown server has to answer.
func (r *Repo) UpdateServerWithVersion(ctx context.Context, srv Server, expected int) (Server, error) {
	if err := requireVersion("update database server", strings.TrimSpace(srv.ID), expected); err != nil {
		return Server{}, err
	}
	return r.updateServer(ctx, srv, &expected)
}

// updateServer is the one implementation of both forms. expected nil is the
// unconditional write; a pointer adds "AND resource_version = ?" to the same
// statement, so the guard cannot drift from the write it protects.
func (r *Repo) updateServer(ctx context.Context, srv Server, expected *int) (Server, error) {
	srv, err := normalizeServer(srv)
	if err != nil {
		return Server{}, err
	}
	now := r.nowMillis()
	var out Server
	err = r.inTx(ctx, func(tx *sql.Tx) error {
		query := `UPDATE sp_database_servers SET
				node_id = ?, engine = ?, name = ?, listen = ?, management_mode = ?,
				version = ?, secret_ref = ?,
				resource_version = resource_version + 1, updated_at = ?
			WHERE id = ?`
		args := []any{r.nodeID, string(srv.Engine), srv.Name, srv.Listen,
			string(srv.ManagementMode), srv.Version, srv.SecretRef, now, srv.ID}
		if expected != nil {
			query += ` AND resource_version = ?`
			args = append(args, *expected)
		}
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("update database server %s: %w", srv.ID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("update database server %s: %w", srv.ID, err)
		}
		if n == 0 {
			if expected == nil {
				return fmt.Errorf("update database server %s: %w", srv.ID, ErrNotFound)
			}
			return versionedMiss("update database server", srv.ID, func() error {
				_, err := getServer(ctx, tx, srv.ID)
				return err
			})
		}
		out, err = getServer(ctx, tx, srv.ID)
		return err
	})
	if err != nil {
		return Server{}, err
	}
	return out, nil
}

// DeleteServer removes the server row and nothing else. Its databases and their
// backups stay: the schema has no cascading foreign key on purpose, and a
// silent cascade would delete catalog rows the API can still name. The service
// layer refuses a server that still has children; a repeated DELETE is
// ErrNotFound so the API can answer 404.
func (r *Repo) DeleteServer(ctx context.Context, id string) error {
	if err := validID("database server", strings.TrimSpace(id)); err != nil {
		return err
	}
	return execOne(ctx, r.db, "delete database server", id,
		`DELETE FROM sp_database_servers WHERE id = ?`, id)
}

// DeleteServerWithVersion is DeleteServer guarded by If-Match: the row is
// removed only when it is still at expected. A moved version is
// ErrVersionConflict with the row intact, and an id that is absent is still
// ErrNotFound. The statement is where the precondition lives; the handler's
// earlier read is only a fast path.
func (r *Repo) DeleteServerWithVersion(ctx context.Context, id string, expected int) error {
	id = strings.TrimSpace(id)
	if err := validID("database server", id); err != nil {
		return err
	}
	if err := requireVersion("delete database server", id, expected); err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM sp_database_servers WHERE id = ? AND resource_version = ?`,
		id, expected)
	if err != nil {
		return fmt.Errorf("delete database server %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete database server %s: %w", id, err)
	}
	if n > 0 {
		return nil
	}
	return versionedMiss("delete database server", id, func() error {
		_, err := getServer(ctx, r.db, id)
		return err
	})
}

// normalizeServer trims the textual fields and enforces the closed sets. It is
// called by both write paths so a create and an update can never disagree about
// what a legal server is.
func normalizeServer(srv Server) (Server, error) {
	srv.ID = strings.TrimSpace(srv.ID)
	if err := validID("database server", srv.ID); err != nil {
		return Server{}, err
	}
	srv.Engine = Engine(strings.TrimSpace(string(srv.Engine)))
	if !srv.Engine.Valid() {
		return Server{}, fmt.Errorf(
			"databaserepo: database server %s: engine %q is not mariadb, postgresql or sqlite",
			srv.ID, srv.Engine)
	}
	srv.Name = strings.TrimSpace(srv.Name)
	if err := requireName("database server", srv.ID, "name", srv.Name); err != nil {
		return Server{}, err
	}
	srv.ManagementMode = ManagementMode(strings.TrimSpace(string(srv.ManagementMode)))
	if !srv.ManagementMode.Valid() {
		return Server{}, fmt.Errorf(
			"databaserepo: database server %s: management mode %q is not managed, adopted or readonly",
			srv.ID, srv.ManagementMode)
	}
	srv.Listen = strings.TrimSpace(srv.Listen)
	srv.Version = strings.TrimSpace(srv.Version)
	// Check the raw value first: trimming would hide a trailing newline that a
	// pasted secret dragged along, and that is exactly the shape this guard is
	// for.
	if err := validSecretRef(srv.SecretRef); err != nil {
		return Server{}, fmt.Errorf("database server %s: %w", srv.ID, err)
	}
	srv.SecretRef = strings.TrimSpace(srv.SecretRef)
	return srv, nil
}
