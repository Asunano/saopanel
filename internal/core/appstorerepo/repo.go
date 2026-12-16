// Package appstorerepo is the agent-side repository for the installed-app
// ledger, sp_appstore_installed (migrations/node/0007_appstore.sql).
//
// It is a storage layer and nothing else:
//
//   - A row says which application version is on disk and how far the node got
//     in the install lifecycle. Manifests, the signed index and the downloaded
//     version directories are files owned by the appstore service above this
//     package; nothing here reads them or decides that a row and a directory
//     agree.
//   - node_id is the id the Repo was built with. A node database belongs to
//     exactly one agent, so the column is written from the repository and a
//     caller cannot choose it (agent-data-ownership §2.8). Record has no field
//     for it, which is the strongest form of that rule.
//   - Two numbers, two meanings (agent-api §7.6): Record.Version is the
//     application version the API calls `app_version`, Record.ResourceVersion
//     is the concurrency version the API calls `version` and the number in the
//     ETag. Re-writing the same application version does not move the second
//     one unless the caller says Record.Bump, so an idempotent retry cannot
//     invalidate every ETag a client holds.
//   - SetState records a transition and never bumps ResourceVersion. Writes a
//     client must observe (install/upgrade/start/stop/remove succeeded) compose
//     SetState with Bump; boot recovery and a background re-read only record
//     what they saw, which must not look like a new version to anyone.
//
// The panel's own store was the behavioural reference before P7-3/P7-5 deleted
// the legacy appstore module and sp_appstore_installed. It could not be reused
// here: it was bound to the panel schema (no node_id, no resource_version) and
// to its writer queue, so the node write path stays separate
// (docs/plan/16, §1.2).
package appstorerepo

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
	// ErrNotFound is an unknown app id, or a write that targeted a row that is
	// not there. The API answers 404 app_not_found.
	ErrNotFound = errors.New("appstorerepo: not found")
)

// Repo reads and writes the node's installed-app table through one database
// handle.
//
// The zero value is not usable. A Repo is safe for concurrent use: every write
// is one transaction, and the node database is pinned to a single connection by
// store.OpenNode, so two Puts on the same id are serialised rather than racing
// for the same row.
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

// inTx runs fn inside one transaction and rolls back on the first error. Every
// write here reads the row it is about to change, so a commit without the
// surrounding transaction could return a row another writer has already
// replaced. fn must use only tx: a query through the pool would wait for the
// connection the transaction holds.
func (r *Repo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("appstorerepo: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("appstorerepo: commit: %w", err)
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

// encodeCaps stores the capability list the way the schema expects: a JSON
// array in a TEXT column, default '[]', never NULL.
func encodeCaps(caps []string) string {
	if len(caps) == 0 {
		return "[]"
	}
	b, err := json.Marshal(caps)
	if err != nil {
		// []string cannot fail to marshal; the column still must stay valid.
		return "[]"
	}
	return string(b)
}

// decodeCaps is strict: a corrupt row is a bug in this package or a hand edit,
// and a write path must not silently treat it as "no capabilities". An empty
// string is the schema's pre-default shape and reads as an empty list.
func decodeCaps(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("caps_json %q: %w", raw, err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// fromMillis reads a stored unix-millisecond timestamp.
func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
