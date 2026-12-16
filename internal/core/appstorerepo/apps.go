package appstorerepo

// sp_appstore_installed: one installed application and how far its lifecycle
// got. This file owns the row shape and the write paths; ETags live in etag.go.
//
// A row is created by an install and deleted by an uninstall, so "no row" and
// not_installed mean the same thing. The explicit state still exists because a
// process that died between the two must be visible as installing/removing
// rather than as absent (panel 06 §5.2, carried over to the node).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// State is one point in the install lifecycle. The strings are the panel's and
// the API's names: they are stored verbatim in the state column.
type State string

const (
	// NotInstalled is a row that outlived its files. A row is normally deleted
	// on uninstall, so this state is what a broken/half-removed app looks like,
	// not a normal resting place.
	NotInstalled State = "not_installed"
	// Installing is a download/extract/unit-write in progress.
	Installing State = "installing"
	// Running is an installed app whose unit is active.
	Running State = "running"
	// Stopped is an installed app whose unit is not active.
	Stopped State = "stopped"
	// Removing is an uninstall in progress.
	Removing State = "removing"
)

// Valid reports whether s is a documented state. The column has no CHECK
// constraint, so this is the only place the closed set is enforced.
func (s State) Valid() bool {
	switch s {
	case NotInstalled, Installing, Running, Stopped, Removing:
		return true
	default:
		return false
	}
}

// Record is one sp_appstore_installed row.
//
// Version is the application version (API app_version), ResourceVersion the
// concurrency version (API version, the ETag number). The lifecycle states are
// in State. Capabilities are the capability names the manifest declared, stored
// as a JSON array.
//
// Bump is not a column: it is the caller's request that this Put be observable
// even though the application version did not change (a reinstall of the same
// version, a unit rewrite). A fresh row starts at 1 whatever Bump says, since
// there is no earlier version for a client to hold.
type Record struct {
	ID              string
	Version         string
	ResourceVersion int
	Build           string
	VersionDir      string
	State           State
	Unit            string
	Capabilities    []string
	Message         string
	UpdatedAt       time.Time

	Bump bool
}

// appColumns is the SELECT list of one row. node_id is deliberately absent:
// Record does not expose ownership, so a row can never be handed to a caller
// as if another node's id were an input. scanApp must match this list.
const appColumns = `id, version, resource_version, build, version_dir, state,
	unit, caps_json, message, updated_at`

// scanApp reads one row in appColumns order.
func scanApp(row scanner) (Record, error) {
	var (
		rec         Record
		state, caps string
		updated     int64
	)
	if err := row.Scan(&rec.ID, &rec.Version, &rec.ResourceVersion, &rec.Build,
		&rec.VersionDir, &state, &rec.Unit, &caps, &rec.Message, &updated); err != nil {
		return Record{}, err
	}
	list, err := decodeCaps(caps)
	if err != nil {
		return Record{}, fmt.Errorf("app %s: %w", rec.ID, err)
	}
	rec.State = State(state)
	rec.Capabilities = list
	rec.UpdatedAt = fromMillis(updated)
	return rec, nil
}

// getApp is the shared read. Both handles it is used with (the pool and a
// transaction) satisfy queryer.
func getApp(ctx context.Context, q queryer, id string) (Record, error) {
	rec, err := scanApp(q.QueryRowContext(ctx,
		`SELECT `+appColumns+` FROM sp_appstore_installed WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, fmt.Errorf("app %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Record{}, fmt.Errorf("get app %s: %w", id, err)
	}
	return rec, nil
}

// Get returns one installed app or wraps ErrNotFound.
func (r *Repo) Get(ctx context.Context, id string) (Record, error) {
	return getApp(ctx, r.db, id)
}

// List returns every row, ordered by id. appstore lists are the set of
// installed apps, not a paginated history, so there is no limit argument; the
// order is the stable key two node snapshots can be merged by. The result is
// never nil, so a JSON encoding of an empty ledger is [] rather than null.
func (r *Repo) List(ctx context.Context) ([]Record, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+appColumns+` FROM sp_appstore_installed ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	defer rows.Close()

	out := make([]Record, 0, 8)
	for rows.Next() {
		rec, err := scanApp(rows)
		if err != nil {
			return nil, fmt.Errorf("list apps: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	return out, nil
}

// Put upserts one app row and returns the stored row.
//
// Repository-owned fields: node_id (this Repo's id) and ResourceVersion. A new
// row is written at resource_version 1; an existing row keeps its counter
// unless the application version changed or the caller set Record.Bump, in
// which case the counter moves by exactly one. The read and the write are in
// one transaction, so the returned row is the one this call wrote and two
// concurrent Puts on the same id are serialised instead of racing.
//
// Everything else in Record replaces what is there: build, version_dir, state,
// unit, capabilities, message. updated_at is stamped from the injected clock,
// never taken from the caller: it is the time this row last changed, and a
// caller-supplied value would only be able to lie about that.
//
// ID and State are required. An empty id cannot address a row, and an empty
// state is not the same fact as not_installed: the panel model says an app that
// is not installed has no row at all, so a row must say which state it is in.
func (r *Repo) Put(ctx context.Context, rec Record) (Record, error) {
	if strings.TrimSpace(rec.ID) == "" {
		return Record{}, errors.New("appstorerepo: put app: id is required")
	}
	if !rec.State.Valid() {
		return Record{}, fmt.Errorf(
			"appstorerepo: put app %s: state %q is not a lifecycle state", rec.ID, rec.State)
	}
	caps := encodeCaps(rec.Capabilities)
	now := r.nowMillis()

	var out Record
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		var (
			storedVersion string
			storedRV      int
		)
		err := tx.QueryRowContext(ctx,
			`SELECT version, resource_version FROM sp_appstore_installed WHERE id = ?`,
			rec.ID).Scan(&storedVersion, &storedRV)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// A fresh row starts its counter at 1: resource_version is a write
			// counter, not the application version (agent-api §7.6).
			_, err = tx.ExecContext(ctx, `INSERT INTO sp_appstore_installed
					(id, node_id, version, resource_version, build, version_dir,
					 state, unit, caps_json, message, updated_at)
				VALUES (?,?,?,1,?,?,?,?,?,?,?)`,
				rec.ID, r.nodeID, rec.Version, rec.Build, rec.VersionDir,
				string(rec.State), rec.Unit, caps, rec.Message, now)
		case err != nil:
			return fmt.Errorf("put app %s: %w", rec.ID, err)
		default:
			next := storedRV
			if rec.Bump || storedVersion != rec.Version {
				next = storedRV + 1
			}
			_, err = tx.ExecContext(ctx, `UPDATE sp_appstore_installed SET
					node_id = ?, version = ?, resource_version = ?, build = ?,
					version_dir = ?, state = ?, unit = ?, caps_json = ?,
					message = ?, updated_at = ?
				WHERE id = ?`,
				r.nodeID, rec.Version, next, rec.Build, rec.VersionDir,
				string(rec.State), rec.Unit, caps, rec.Message, now, rec.ID)
		}
		if err != nil {
			return fmt.Errorf("put app %s: %w", rec.ID, err)
		}
		out, err = getApp(ctx, tx, rec.ID)
		return err
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// SetState moves an existing row's state and message.
//
// It touches only state, message and updated_at, and never bumps
// resource_version: recording that a process is now installing is not the same
// event as the install having succeeded, and a boot pass re-reading what a dead
// run left behind must not make every cached ETag stale. The lifecycle writes
// that a client has to observe pair this with Bump.
//
// It returns the stored row, so a caller can answer with the current ETag
// without a second read, and wraps ErrNotFound when the id is unknown.
func (r *Repo) SetState(ctx context.Context, id string, st State, message string) (Record, error) {
	if !st.Valid() {
		return Record{}, fmt.Errorf(
			"appstorerepo: set app %s state: %q is not a lifecycle state", id, st)
	}
	var out Record
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE sp_appstore_installed
			SET state = ?, message = ?, updated_at = ? WHERE id = ?`,
			string(st), message, r.nowMillis(), id)
		if err != nil {
			return fmt.Errorf("set app %s state: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("set app %s state: %w", id, err)
		}
		if n == 0 {
			return fmt.Errorf("app %s: %w", id, ErrNotFound)
		}
		out, err = getApp(ctx, tx, id)
		return err
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Bump moves resource_version by exactly one and returns the stored row.
//
// It is the explicit half of the rule in SetState: start/stop/reload/reinstall
// succeed without changing the application version, and clients holding an ETag
// must still learn that the row moved. updated_at moves with it, because the
// row did change. A second Bump is a second observable write; that is the
// caller's business, not this package's.
//
// Wrap ErrNotFound when the id is unknown.
func (r *Repo) Bump(ctx context.Context, id string) (Record, error) {
	var out Record
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE sp_appstore_installed
			SET resource_version = resource_version + 1, updated_at = ?
			WHERE id = ?`, r.nowMillis(), id)
		if err != nil {
			return fmt.Errorf("bump app %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("bump app %s: %w", id, err)
		}
		if n == 0 {
			return fmt.Errorf("app %s: %w", id, ErrNotFound)
		}
		out, err = getApp(ctx, tx, id)
		return err
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Delete removes the row and nothing else: the version directory and the unit
// belong to the installer/uninstaller, and a row without a directory (or the
// other way round) is exactly what the UI is supposed to be able to show.
//
// Wrap ErrNotFound when there was no such row, so a repeated DELETE is a 404
// rather than a silent success.
func (r *Repo) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM sp_appstore_installed WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete app %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete app %s: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("app %s: %w", id, ErrNotFound)
	}
	return nil
}
