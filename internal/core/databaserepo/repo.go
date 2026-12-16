// Package databaserepo is the agent-side repository for the node's database
// registry: sp_database_servers, sp_databases and sp_database_backups
// (migrations/node/0009_database.sql).
//
// It is a storage layer and nothing else:
//
//   - No credentials cross this package. Server.SecretRef is an agent-local
//     0600 file reference and the repository refuses a value shaped like a DSN;
//     no password, admin DSN or connection string is a column or a field. The
//     panel never reads these rows for credentials (plan 16 §3.6).
//   - node_id is the id the Repo was built with. A node database belongs to
//     exactly one agent, so the column is written from the repository and a
//     caller cannot choose it (agent-data-ownership §2.8). None of the row
//     types has a field for it, which is the strongest form of that rule.
//   - Two numbers, two names (agent-api §7.6). Server.Version is the engine
//     version the API calls `engine_version`; Server.ResourceVersion is the
//     concurrency version the API calls `version` and the number in the ETag.
//     Creating a server writes resource_version 1 and every successful
//     UpdateServer moves it by exactly one. A database row carries a
//     resource_version too, but P4d-1 has no write that changes a database
//     definition, so a fresh row stays at 1 until such a write is added.
//   - A backup has no resource_version at all. It is content plus a state; the
//     write precondition for backup actions is the parent server's If-Match,
//     not a counter of the dump row itself (agent-api §7.7).
//   - Deletes do not cascade. The schema has no foreign keys on purpose, so
//     deleting a server leaves its databases and their backups in place, and
//     deleting a schema leaves retained dumps. The service layer sequences the
//     deletes and refuses one that still has children; a repository that
//     cascaded silently would destroy a catalog row the API can still name.
//
// The panel's own store was the behavioural reference before P7-3/P7-5 deleted
// the legacy database module and its tables. It could not be reused: it was
// bound to the panel schema (no resource_version, `DEFAULT 'local'`), to its
// writer queue and to its app/state columns, so the node write path stays
// separate (docs/plan/16, §1.2).
package databaserepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Typed failures. Callers translate these into API codes; a raw driver error is
// never the only thing they get for a state the API has a name for.
var (
	// ErrNotFound is an unknown server, database or backup id, or a delete that
	// targeted a row that is not there. The API answers 404.
	ErrNotFound = errors.New("databaserepo: not found")
	// ErrExists is a primary-key collision or a duplicate schema name on one
	// server. The API answers 409 database_conflict.
	ErrExists = errors.New("databaserepo: already exists")
	// ErrVersionConflict is a conditional write whose expected resource_version
	// is not the row's current one (agent-api §7.3). The row is untouched and
	// the API answers 409 version_conflict; the caller re-reads and retries.
	ErrVersionConflict = errors.New("databaserepo: version conflict")
	// ErrParentNotFound is a child write whose parent server row is absent: the
	// parent is what is gone, so the API's 404 names the server, not the child.
	ErrParentNotFound = errors.New("databaserepo: parent not found")
)

// Repo reads and writes the node's database registry through one database
// handle.
//
// The zero value is not usable. A Repo is safe for concurrent use: every write
// is one statement or one transaction, and the node database is pinned to a
// single connection by store.OpenNode.
type Repo struct {
	db     *sql.DB
	nodeID string
	now    func() time.Time
}

// New builds a repository. nodeID is the agent's own id and is written to every
// row. now is injected so tests and fixtures get deterministic timestamps; nil
// means time.Now.
func New(db *sql.DB, nodeID string, now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{db: db, nodeID: nodeID, now: now}
}

// NodeID is the identity this repository stamps on writes.
func (r *Repo) NodeID() string { return r.nodeID }

// nowMillis is the one clock read a write performs, in the representation the
// schema stores (INTEGER unix milliseconds).
func (r *Repo) nowMillis() int64 { return r.now().UTC().UnixMilli() }

// millis reads a required unix-millisecond column.
func millis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// inTx runs fn inside one transaction and rolls back on the first error. Every
// write that returns a row reads it inside the same transaction, so the
// resource_version a caller gets back is the one this call wrote. fn must use
// only tx: a query through the pool would wait for the connection the
// transaction holds.
func (r *Repo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("databaserepo: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("databaserepo: commit: %w", err)
	}
	return nil
}

// queryer is the subset of *sql.DB and *sql.Tx a shared read needs, so the same
// helper serves a one-shot call and the inside of a transaction.
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// scanner is the Scan half shared by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// execOne runs one write that must affect exactly one row. A 0-row result is
// ErrNotFound: every caller of this helper names a row it expects to exist, and
// a repeated DELETE is a 404 rather than a silent success.
func execOne(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, what, id, query string, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	if n == 0 {
		return fmt.Errorf("%s %s: %w", what, id, ErrNotFound)
	}
	return nil
}

// versionedMiss classifies a guarded write that changed no row: an id the
// guarded statement does not match because it is absent is ErrNotFound, while a
// row that exists at another resource_version is ErrVersionConflict (agent-api
// §7.3). exists reads the row the guarded statement targeted and reports
// ErrNotFound or nil; any other failure is passed through unchanged.
func versionedMiss(what, id string, exists func() error) error {
	switch err := exists(); {
	case errors.Is(err, ErrNotFound):
		return fmt.Errorf("%s %s: %w", what, id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("%s %s: %w", what, id, err)
	default:
		return fmt.Errorf("%s %s: %w", what, id, ErrVersionConflict)
	}
}

// requireVersion rejects a guarded write whose expected version is not a
// positive counter. The API parses If-Match before it gets here, so this is the
// repository's own guard against a caller that forgot the precondition.
func requireVersion(kind, id string, expected int) error {
	if expected <= 0 {
		return fmt.Errorf("databaserepo: %s %s: expected resource version must be positive", kind, id)
	}
	return nil
}

// classifyWrite turns a SQLite unique/PK violation into ErrExists, so a caller
// never has to read the driver message to learn that the row is already there.
// The match is on the message rather than the driver's error type: the text is
// stable across modernc and mattn, and this package must not depend on which
// driver registered the "sqlite" name.
func classifyWrite(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%w: %v", ErrExists, err)
	}
	return err
}

// validID keeps an id addressable and safe to write into an ETag. The id is the
// API path segment and part of the quoted validator, so a space, a slash or a
// quote would make the resource impossible to address or match. A colon is
// allowed: a database id is conventionally "<server-id>:<database-name>", the
// same shape the panel already uses.
func validID(kind, id string) error {
	switch {
	case id == "":
		return fmt.Errorf("databaserepo: %s id is required", kind)
	case len(id) > 64:
		return fmt.Errorf("databaserepo: %s id %q is longer than 64 bytes", kind, id)
	case strings.ContainsAny(id, " \t\r\n/\\\""):
		return fmt.Errorf("databaserepo: %s id %q contains a space, slash or quote", kind, id)
	default:
		return nil
	}
}

// requireName rejects an empty display/engine name. Names are not identifiers
// here: an engine schema name may contain almost anything, but it still has to
// be the name of something.
func requireName(kind, id, field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("databaserepo: %s %s: %s is required", kind, id, field)
	}
	return nil
}

// validSecretRef keeps a credential out of the row. secret_ref is the path of a
// 0600 file the agent wrote; a DSN or a password pasted into it is the one
// mistake this layer can still catch, and it must be caught before it reaches
// the database file (plan 16 §3.6: no plaintext password/DSN).
func validSecretRef(ref string) error {
	lower := strings.ToLower(ref)
	for _, bad := range []string{"://", "@tcp(", "@unix(", "password=", "passwd="} {
		if strings.Contains(lower, bad) {
			return fmt.Errorf(
				"databaserepo: secret_ref looks like a DSN or password, not a file reference")
		}
	}
	if strings.ContainsAny(ref, "\r\n\x00") {
		return fmt.Errorf("databaserepo: secret_ref contains a control character")
	}
	return nil
}
