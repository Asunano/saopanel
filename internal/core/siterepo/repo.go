// Package siterepo is the agent-side repository for the site tables of the
// node database (migrations/node/0002_sites.sql, 0004_site_certificates_backups.sql
// and 0005_sites_node_id.sql).
//
// It is a storage layer and nothing else:
//
//   - Every row with a node_id column carries the id the Repo was built with.
//     A node database belongs to exactly one agent (agent-data-ownership §2.8),
//     so a caller cannot choose another node's id; the field is overwritten on
//     write rather than trusted. Versions and trash rows have no such column:
//     they belong to a site, and the site says which node owns it.
//   - resource_version moves only through the named write paths (CreateSite,
//     UpdateSiteWithVersion, CommitVersion). A read, a probe or a background
//     observation never bumps it, because the number is what an If-Match
//     precondition compares and a cache invalidates on.
//   - The two version counters keep their separate meanings: Site.Version is
//     the configuration version and Site.ResourceVersion the concurrency
//     version behind the ETag (agent-api §7.6, §7.1).
//
// The schema has no foreign keys on purpose, so referential integrity is the
// caller's: a version row is written for a site that exists, in the same
// logical change. Multi-row writes use a transaction because SQLite has one
// writer and a half-applied change is worse than a retry.
//
// The panel's own stores were the behavioural reference before P7-3/P7-5
// deleted the legacy site module and its tables. They could not be reused
// here: they were bound to the panel schema (no node_id, no resource_version)
// and to its writer queue, so the node write path stays separate
// (docs/plan/15, §1.2). internal/site now carries only the shared model and
// rendering that the agent still uses.
package siterepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Typed failures. Callers translate these into API codes; no raw driver error
// is ever the only thing they get for a state the API has a name for.
var (
	// ErrNotFound is an unknown site, version, trash entry, certificate or
	// backup id.
	ErrNotFound = errors.New("siterepo: not found")
	// ErrExists is a primary-key/unique collision: the row is already there.
	ErrExists = errors.New("siterepo: already exists")
	// ErrVersionConflict is an If-Match/expected_version mismatch. The row was
	// not changed.
	ErrVersionConflict = errors.New("siterepo: resource version conflict")
	// ErrConflict is a legal row in a state the write cannot start from, for
	// example committing a version that is not pending or restoring a trash
	// entry twice.
	ErrConflict = errors.New("siterepo: state conflict")
)

// Repo reads and writes the node's site tables through one database handle.
//
// The zero value is not usable. A Repo is safe for concurrent use: every write
// is either a single statement or one BeginTx block, and the node database is
// pinned to a single connection by store.OpenNode.
type Repo struct {
	db     *sql.DB
	nodeID string
	now    func() time.Time
}

// New builds a repository. nodeID is the agent's own id and is written to
// every row that has a node_id column. now is injected so tests and fixtures
// get deterministic timestamps; nil means time.Now.
func New(db *sql.DB, nodeID string, now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{db: db, nodeID: nodeID, now: now}
}

// NodeID is the identity this repository stamps on writes.
func (r *Repo) NodeID() string { return r.nodeID }

// nowMillis is the one clock read a write performs, in the representation the
// schema stores (INTEGER unix milliseconds, like the panel's rows).
func (r *Repo) nowMillis() int64 { return r.now().UTC().UnixMilli() }

// inTx runs fn inside one transaction and rolls back on the first error. SQLite
// has exactly one writer, so a multi-row change that is not in a transaction
// can be observed half applied after a crash. fn must use only tx: a query
// through the pool would wait for the connection the transaction holds.
func (r *Repo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("siterepo: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("siterepo: commit: %w", err)
	}
	return nil
}

// queryer is the subset of *sql.DB and *sql.Tx a shared read needs. It exists
// so one scan/status helper serves both a one-shot call and the inside of a
// transaction without knowing which handle it has.
type queryer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// scanner is the Scan half shared by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// classifyWrite turns a SQLite unique/PK violation into ErrExists, so a caller
// never has to read the driver message to learn that the row is already there.
// The match is on the message rather than the driver's error type: the text is
// stable across modernc and mattn, and the package must not depend on which
// driver registered the "sqlite" name.
func classifyWrite(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%w: %v", ErrExists, err)
	}
	return err
}

// encodeDomains stores the domain list the way the schema expects: a JSON
// array in a TEXT column, never a JSON column and never NULL.
func encodeDomains(domains []string) string {
	if domains == nil {
		return "[]"
	}
	b, err := json.Marshal(domains)
	if err != nil {
		// []string cannot fail to marshal; the column still must stay valid.
		return "[]"
	}
	return string(b)
}

// decodeDomains is strict: a corrupt row is a bug in this package or a hand
// edit, and a write path must not silently treat it as "no domains". The read
// API is deliberately more forgiving (it degrades to []); the repository is
// where the value is owned.
func decodeDomains(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("domains: %w", err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// nullText stores the empty string as SQL NULL for the optional columns, so
// "no approval" reads as absent rather than as an approval with an empty jti.
func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// nullTime stores a nil/zero time as SQL NULL.
func nullTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().UnixMilli()
}

// optTime stores a zero time as SQL NULL.
func optTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().UnixMilli()
}

// timeOrNil reads a nullable unix-millisecond column.
func timeOrNil(ms sql.NullInt64) *time.Time {
	if !ms.Valid {
		return nil
	}
	t := time.UnixMilli(ms.Int64).UTC()
	return &t
}

// millis reads a required unix-millisecond column.
func millis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// boolInt is the schema's boolean representation (SQLite has no bool).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
