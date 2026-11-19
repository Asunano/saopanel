// Package state records what the panel installed (table sp_appstore_installed).
//
// The database is the record, not the filesystem: a directory that exists but
// has no row is a half-finished attempt from a crash, and a row without a
// directory is what the UI must show as broken instead of pretending.
package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// State is one point in the install lifecycle.
type State string

// The transitions of 06 §5.2.
const (
	NotInstalled State = "not_installed"
	Installing   State = "installing"
	Running      State = "running"
	Stopped      State = "stopped"
	Removing     State = "removing"
)

// Record is one installed application.
type Record struct {
	ID           string
	Version      string
	Build        string
	VersionDir   string
	State        State
	Unit         string
	Capabilities []string
	Message      string
}

// Execer is the single-writer queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store reads and writes the table.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New builds a store.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Put upserts a record.
func (s *Store) Put(ctx context.Context, r Record) error {
	caps, err := json.Marshal(r.Capabilities)
	if err != nil {
		caps = []byte("[]")
	}
	return s.w.Exec(ctx, `INSERT INTO sp_appstore_installed
		(id, version, build, version_dir, state, unit, caps_json, message, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			version=excluded.version, build=excluded.build, version_dir=excluded.version_dir,
			state=excluded.state, unit=excluded.unit, caps_json=excluded.caps_json,
			message=excluded.message, updated_at=excluded.updated_at`,
		r.ID, r.Version, r.Build, r.VersionDir, string(r.State), r.Unit, string(caps), r.Message,
		s.now().UnixMilli())
}

// SetState moves an existing row.
func (s *Store) SetState(ctx context.Context, id string, st State, message string) error {
	return s.w.Exec(ctx, `UPDATE sp_appstore_installed SET state=?, message=?, updated_at=? WHERE id=?`,
		string(st), message, s.now().UnixMilli(), id)
}

// Delete drops the row (uninstall finished).
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.w.Exec(ctx, `DELETE FROM sp_appstore_installed WHERE id=?`, id)
}

// Get returns one record.
func (s *Store) Get(ctx context.Context, id string) (Record, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, version, build, version_dir, state, unit, caps_json, message
		FROM sp_appstore_installed WHERE id=?`, id)
	return scanOne(row)
}

// List returns every installed app, sorted by id.
func (s *Store) List(ctx context.Context) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, version, build, version_dir, state, unit, caps_json, message
		FROM sp_appstore_installed ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("appstore: list: %w", err)
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		r, _, err := scanOne(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanOne(row interface{ Scan(...any) error }) (Record, bool, error) {
	var r Record
	var st, caps string
	err := row.Scan(&r.ID, &r.Version, &r.Build, &r.VersionDir, &st, &r.Unit, &caps, &r.Message)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("appstore: scan: %w", err)
	}
	r.State = State(st)
	_ = json.Unmarshal([]byte(caps), &r.Capabilities)
	return r, true, nil
}
