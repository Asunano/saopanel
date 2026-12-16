package jobrepo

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
	// ErrNotFound is an unknown job id.
	ErrNotFound = errors.New("jobrepo: not found")
	// ErrNoJob means ClaimNext found no queued row. It is not an error in the
	// database, and a dispatcher loops on it.
	ErrNoJob = errors.New("jobrepo: no queued job")
	// ErrConflict is a legal row in a state the write cannot start from, for
	// example finishing a job twice or cancelling a terminal one. It is also
	// what a duplicate primary key returns on Create.
	ErrConflict = errors.New("jobrepo: state conflict")
)

// Repo reads and writes the node's job tables through one database handle.
//
// The zero value is not usable. A Repo is safe for concurrent use: every write
// is either one statement or one BeginTx block, and the node database is pinned
// to a single connection by store.OpenNode.
type Repo struct {
	db     *sql.DB
	nodeID string
	now    func() time.Time
}

// New builds a repository. nodeID is the agent's own id and is written to every
// job row. now is injected so tests get deterministic timestamps; nil means
// time.Now.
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

// inTx runs fn inside one transaction and rolls back on the first error. SQLite
// has exactly one writer, so a multi-row change that is not in a transaction
// can be observed half applied after a crash. fn must use only tx: a query
// through the pool would wait for the connection the transaction holds.
func (r *Repo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("jobrepo: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("jobrepo: commit: %w", err)
	}
	return nil
}

// queryer is the subset of *sql.DB and *sql.Tx an existence check needs, so the
// same helper serves a one-shot call and the inside of a transaction.
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// scanner is the Scan half shared by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// jobExists answers the question a 0-row UPDATE leaves open: is the id unknown
// (ErrNotFound) or known but in the wrong state (ErrConflict)?
func (r *Repo) jobExists(ctx context.Context, q queryer, id string) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM jobs WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lookup job %s: %w", id, err)
	}
	return true, nil
}

// affected checks the result of a guarded UPDATE and turns "no row changed"
// into the typed error the caller branches on.
func (r *Repo) affected(ctx context.Context, q queryer, id string, res sql.Result, err error) error {
	if err != nil {
		return fmt.Errorf("update job %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update job %s: %w", id, err)
	}
	if n > 0 {
		return nil
	}
	exists, err := r.jobExists(ctx, q, id)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("job %s: %w", id, ErrNotFound)
	}
	return fmt.Errorf("job %s: %w", id, ErrConflict)
}

// classifyWrite turns a SQLite unique/PK violation into ErrConflict, so a
// duplicate id never reaches the caller as a bare driver message. The match is
// on the message rather than a driver error type: the text is stable across
// modernc and mattn, and this package must not depend on which driver
// registered the "sqlite" name.
func classifyWrite(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return err
}

// fromMillis reads a stored unix-millisecond timestamp. Zero means "not set",
// not 1970: a queued job has no started_at and a running one no finished_at.
func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// toMillis stores a zero time as 0, the schema's "not set".
func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixMilli()
}

// boolInt is the schema's boolean representation (SQLite has no bool).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullExit stores a nil exit code as SQL NULL: "never exited" is not zero.
func nullExit(code *int) any {
	if code == nil {
		return nil
	}
	return *code
}
