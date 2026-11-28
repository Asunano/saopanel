package database

// The recycle bin's storage half.
//
// A soft delete writes one column, so the row keeps its display name, engine,
// secret reference and management gate. Everything that addresses a live
// source filters deleted_at = 0; only this file reads the deleted rows back.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const trashColumns = `id, engine, display_name, deleted_at`

// Trash lists the trashed sources, newest deletion first.
func (s *sourceStore) Trash(ctx context.Context) ([]TrashEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+trashColumns+`
		FROM sp_database_sources WHERE deleted_at > 0
		ORDER BY deleted_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrashEntry, 0, 4)
	for rows.Next() {
		v, err := scanTrashEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// TrashEntry reads one trashed source. A live row is not a trash entry.
func (s *sourceStore) TrashEntry(ctx context.Context, id string) (TrashEntry, error) {
	if err := s.ready(); err != nil {
		return TrashEntry{}, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+trashColumns+`
		FROM sp_database_sources WHERE id = ? AND deleted_at > 0`, id)
	v, err := scanTrashEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return TrashEntry{}, coded(CodeTrashNotFound, "database trash entry not found: "+id)
	}
	return v, err
}

// SoftDelete moves a live source to the trash and returns what was moved.
func (s *sourceStore) SoftDelete(ctx context.Context, id string) (TrashEntry, error) {
	if err := s.ready(); err != nil {
		return TrashEntry{}, err
	}
	now := s.now().UTC().UnixMilli()
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_sources
		SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at = 0`,
		now, now, id)
	if err != nil {
		return TrashEntry{}, err
	}
	if n == 0 {
		return TrashEntry{}, coded(CodeNotFound, "database not found: "+id)
	}
	return s.TrashEntry(ctx, id)
}

// Restore clears deleted_at and returns the live row again.
func (s *sourceStore) Restore(ctx context.Context, id string) (Source, error) {
	if err := s.ready(); err != nil {
		return Source{}, err
	}
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_sources
		SET deleted_at = 0, updated_at = ? WHERE id = ? AND deleted_at > 0`,
		s.now().UTC().UnixMilli(), id)
	if err != nil {
		return Source{}, err
	}
	if n == 0 {
		return Source{}, coded(CodeTrashNotFound, "database trash entry not found: "+id)
	}
	return s.Get(ctx, id)
}

// Purge removes one trashed row for good. The secret files are removed by the
// caller first, so an unremovable secret leaves the row for a retry.
func (s *sourceStore) Purge(ctx context.Context, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	n, err := s.w.ExecResult(ctx,
		`DELETE FROM sp_database_sources WHERE id = ? AND deleted_at > 0`, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return coded(CodeTrashNotFound, "database trash entry not found: "+id)
	}
	return nil
}

func scanTrashEntry(row interface{ Scan(...any) error }) (TrashEntry, error) {
	var v TrashEntry
	var deleted int64
	if err := row.Scan(&v.ID, &v.Engine, &v.DisplayName, &deleted); err != nil {
		return TrashEntry{}, err
	}
	v.DeletedAt = time.UnixMilli(deleted).UTC()
	v.PurgeAt = v.DeletedAt.Add(trashRetention)
	return v, nil
}
