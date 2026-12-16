package uploadrepo

// Session state transitions and the cleanup queries. Split from repo.go when
// the package crossed the 400-line architecture budget; the transaction
// boundaries are still one per call.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (r *Repo) ClaimComplete(ctx context.Context, id string) (Session, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: begin claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	s, err := scanSession(tx.QueryRowContext(ctx, selectSession+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: claim read: %w", err)
	}
	// A done row is a replay, not a second commit: return the stored result and
	// let the handler answer 200 without touching the target.
	if s.State == StateDone {
		return s, ErrAlreadyDone
	}
	if !r.now().UTC().Before(s.ExpiresAt) {
		return Session{}, ErrExpired
	}
	if s.State != StateOpen {
		return Session{}, ErrConflict
	}
	now := r.now().UTC().UnixMilli()
	res, err := tx.ExecContext(ctx, `UPDATE upload_sessions
		SET state = ?, updated_at = ? WHERE id = ? AND state = ?`,
		string(StateCompleting), now, id, string(StateOpen))
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: claim update: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return Session{}, ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("uploadrepo: commit claim: %w", err)
	}
	s.State = StateCompleting
	s.UpdatedAt = time.UnixMilli(now).UTC()
	return s, nil
}

// MarkDone moves completing -> done and stores the result the client received.
// It is a conditional update, so a complete that lost the claim cannot mark the
// row. The staging file is removed by the caller; the row is retained for the
// replay window and then deleted by the cleanup pass.
func (r *Repo) MarkDone(ctx context.Context, id, resultJSON string) (bool, error) {
	now := r.now().UTC().UnixMilli()
	res, err := r.db.ExecContext(ctx, `UPDATE upload_sessions
		SET state = ?, result_json = ?, completed_at = ?,
			received_bytes = size, updated_at = ?
		WHERE id = ? AND state = ?`,
		string(StateDone), resultJSON, now, now, id, string(StateCompleting))
	if err != nil {
		return false, fmt.Errorf("uploadrepo: mark done: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("uploadrepo: mark done rows: %w", err)
	}
	return n == 1, nil
}

// ExpiredDone lists done sessions older than the replay window.
func (r *Repo) ExpiredDone(ctx context.Context, before time.Time, limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 128
	}
	rows, err := r.db.QueryContext(ctx, selectSession+
		` WHERE state = ? AND completed_at <= ? ORDER BY completed_at LIMIT ?`,
		string(StateDone), before.UTC().UnixMilli(), limit)
	if err != nil {
		return nil, fmt.Errorf("uploadrepo: list done: %w", err)
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("uploadrepo: scan done: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("uploadrepo: iterate done: %w", err)
	}
	return out, nil
}

// SetReceived advances the committed prefix with a compare-and-swap on the
// value the caller read. false means another request moved it first.
func (r *Repo) SetReceived(ctx context.Context, id string, expected, received int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE upload_sessions
		SET received_bytes = ?, updated_at = ?
		WHERE id = ? AND state = ? AND received_bytes = ?`,
		received, r.now().UTC().UnixMilli(), id, string(StateOpen), expected)
	if err != nil {
		return false, fmt.Errorf("uploadrepo: advance chunk: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("uploadrepo: advance chunk rows: %w", err)
	}
	return n == 1, nil
}

// Finish removes one row in any state and returns it. It is the cleanup of a
// committed, failed or cancelled session; a missing row is ErrNotFound so a
// caller can tell "already gone" from "removed now".
func (r *Repo) Finish(ctx context.Context, id string) (Session, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: begin finish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	s, err := scanSession(tx.QueryRowContext(ctx, selectSession+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: finish read: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ?`, id); err != nil {
		return Session{}, fmt.Errorf("uploadrepo: finish delete: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("uploadrepo: commit finish: %w", err)
	}
	return s, nil
}

// Cancel removes an open session. A completing session is ErrConflict: the
// commit owns the staging file and must finish or fail first. Cancelling an
// expired session is allowed and returns the row, because the caller's job is
// to remove the bytes either way.
func (r *Repo) Cancel(ctx context.Context, id string) (Session, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: begin cancel: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	s, err := scanSession(tx.QueryRowContext(ctx, selectSession+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: cancel read: %w", err)
	}
	if s.State != StateOpen {
		return Session{}, ErrConflict
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ? AND state = ?`,
		id, string(StateOpen))
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: cancel delete: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return Session{}, ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("uploadrepo: commit cancel: %w", err)
	}
	return s, nil
}

// ExpiredOpen lists open sessions past their deadline, oldest first. The
// cleanup pass deletes each with DeleteOpen; the conditional delete is what
// keeps it from racing a complete that claimed the row meanwhile.
func (r *Repo) ExpiredOpen(ctx context.Context, now time.Time, limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 128
	}
	rows, err := r.db.QueryContext(ctx, selectSession+
		` WHERE state = ? AND expires_at <= ? ORDER BY expires_at LIMIT ?`,
		string(StateOpen), now.UTC().UnixMilli(), limit)
	if err != nil {
		return nil, fmt.Errorf("uploadrepo: list expired: %w", err)
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("uploadrepo: scan expired: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("uploadrepo: iterate expired: %w", err)
	}
	return out, nil
}

// DeleteOpen removes one open session and reports whether this call removed it.
// A row claimed by complete is left alone.
func (r *Repo) DeleteOpen(ctx context.Context, id string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ? AND state = ?`,
		id, string(StateOpen))
	if err != nil {
		return false, fmt.Errorf("uploadrepo: delete open: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("uploadrepo: delete open rows: %w", err)
	}
	return n == 1, nil
}

// ResetStaleCompleting returns a commit that stopped heartbeating to open, so a
// crashed complete does not wedge the session until expiry. The bytes are still
// the committed prefix, so the client chooses to retry or cancel.
func (r *Repo) ResetStaleCompleting(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE upload_sessions SET state = ?, updated_at = ?
		WHERE state = ? AND updated_at < ?`,
		string(StateOpen), r.now().UTC().UnixMilli(), string(StateCompleting),
		before.UTC().UnixMilli())
	if err != nil {
		return 0, fmt.Errorf("uploadrepo: reset stale: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("uploadrepo: reset stale rows: %w", err)
	}
	return n, nil
}

// DeleteAll removes every session and returns them. It runs once at agent
// startup: no request of a previous process can still be streaming, so every
// staging file is dead weight and every row would only be cleaned at expiry.
func (r *Repo) DeleteAll(ctx context.Context) ([]Session, error) {
	rows, err := r.db.QueryContext(ctx, selectSession)
	if err != nil {
		return nil, fmt.Errorf("uploadrepo: list all: %w", err)
	}
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("uploadrepo: scan all: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("uploadrepo: close all: %w", err)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("uploadrepo: iterate all: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM upload_sessions`); err != nil {
		return nil, fmt.Errorf("uploadrepo: delete all: %w", err)
	}
	return out, nil
}

// TempPaths is the set of staging files live rows reference, used by the
// orphan sweep. A file absent from this set is not owned by a session.
func (r *Repo) TempPaths(ctx context.Context) (map[string]struct{}, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT temp_path FROM upload_sessions`)
	if err != nil {
		return nil, fmt.Errorf("uploadrepo: list temp paths: %w", err)
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("uploadrepo: scan temp path: %w", err)
		}
		out[p] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("uploadrepo: iterate temp paths: %w", err)
	}
	return out, nil
}

// selectSession is one column list shared by every read, so a new column only
// has to be added in two places (here and scanSession).
