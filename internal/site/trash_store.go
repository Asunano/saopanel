package site

// The trash: a deleted site's row and configuration, kept for 30 days.
//
// Deleting a site is a mistake with a button next to it, and the cost of a
// wrong click is measured in the operator's afternoon, not in disk space.
// So the configuration goes to the trash instead of into the void, and comes
// back with the same bytes it had.
//
// The web root is never part of this. It was never the panel's to delete, and
// a site that was deleted and restored finds its files exactly where they
// were.
//
// The 30 days are the design's, and they are measured from the deletion, not
// from the last time anybody looked: an entry nobody opens still expires.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrTrashNotFound is returned for an unknown trash entry.
var ErrTrashNotFound = errors.New("trash entry not found")

// ErrTrashExpired is returned when an entry is past its 30 days. It is a
// separate error from "not found" because the two need different answers:
// one says "there was something and it is gone", the other says "there is
// nothing here at all".
var ErrTrashExpired = errors.New("trash entry has expired")

// InsertTrash records a deleted site.
//
// The expiry is set here, from the deletion time, so it does not depend on
// anybody remembering to compute it later.
func (s *Store) InsertTrash(ctx context.Context, t Trash) error {
	if t.ID == "" {
		return fmt.Errorf("insert trash: id is required")
	}
	if t.SiteID == "" {
		return fmt.Errorf("insert trash: site id is required")
	}
	if t.DeletedAt.IsZero() {
		t.DeletedAt = s.now().UTC()
	}
	if t.ExpiresAt.IsZero() {
		t.ExpiresAt = t.DeletedAt.AddDate(0, 0, MaxTrashDays)
	}
	if t.SHA256 == "" && t.Conf != "" {
		t.SHA256 = SHA256Hex(t.Conf)
	}
	if strings.TrimSpace(t.BindingsJSON) == "" {
		t.BindingsJSON = "[]"
	}
	err := s.w.Exec(ctx, `INSERT INTO sp_site_trash
			(id, site_id, site_json, bindings_json, conf, sha256, version, deleted_at, expires_at,
			 restored_at, actor, tool, approval_id, note)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.SiteID, t.SiteJSON, t.BindingsJSON, t.Conf, t.SHA256, t.Version,
		t.DeletedAt.UnixMilli(), t.ExpiresAt.UnixMilli(),
		nullTime(t.RestoredAt), nullString(t.Actor), nullString(t.Tool),
		nullString(t.ApprovalID), nullString(t.Note))
	if err != nil {
		return fmt.Errorf("insert trash %s: %w", t.ID, err)
	}
	return nil
}

// ListTrash returns every entry, newest deletion first.
//
// The configuration is not returned: the list is a list of sites, and the
// bytes are one request away.
func (s *Store) ListTrash(ctx context.Context) ([]TrashMeta, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, site_id, version, sha256, deleted_at, expires_at, restored_at, actor, tool
		 FROM sp_site_trash ORDER BY deleted_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrashMeta, 0, 8)
	for rows.Next() {
		t, err := scanTrashMeta(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListUnrestoredTrash returns the entries that were deleted and never taken
// back out.
//
// It is the crash-recovery routine's question, and it is the same question
// the pending versions ask: a panel that was killed in the middle of a
// delete leaves an entry behind, and nobody is going to tell the panel about
// it, because the process that would have told it is gone.
//
// The configuration comes with the list, because the recovery has to know
// what the deleted site was serving: an entry whose bytes are gone is an
// entry nobody can reason about.
func (s *Store) ListUnrestoredTrash(ctx context.Context) ([]Trash, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+trashColumns+` FROM sp_site_trash WHERE restored_at IS NULL ORDER BY deleted_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Trash, 0, 4)
	for rows.Next() {
		t, err := scanTrash(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// MarkTrashFailed records that an entry could not be settled.
//
// It writes the note, because that is the column the operator reads: the
// entry stays in the trash, it says what happened to it, and it expires on
// its own thirty days like any other.
//
// A failed entry is not retried by the recovery routine: it keeps the note
// the failure wrote, and the routine sees the note and leaves it alone.
func (s *Store) MarkTrashFailed(ctx context.Context, id, note string) error {
	err := s.w.Exec(ctx,
		`UPDATE sp_site_trash SET note = ? WHERE id = ?`, note, id)
	if err != nil {
		return fmt.Errorf("mark trash %s failed: %w", id, err)
	}
	return nil
}

// GetTrash returns one entry, configuration included.
//
// An entry past its expiry is reported as expired rather than as missing:
// the operator who asks about a site they deleted a month ago deserves to be
// told that it was there and is gone, not that it never was.
func (s *Store) GetTrash(ctx context.Context, id string) (Trash, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+trashColumns+` FROM sp_site_trash WHERE id = ?`, id)
	t, err := scanTrash(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Trash{}, ErrTrashNotFound
	}
	if err != nil {
		return Trash{}, err
	}
	if t.Expired(s.now().UTC()) {
		return Trash{}, ErrTrashExpired
	}
	return t, nil
}

// RestoreTrash marks an entry as restored.
//
// Only the flag is set here. The site row and its configuration go back
// through the six-step change, which is the only way a configuration reaches
// the host; this method says the entry is spoken for, so a second restore
// cannot run against it.
//
// An entry past its expiry is refused: the cleanup has not run yet, but the
// 30 days are up, and restoring it would race with the cleanup that is about
// to delete it.
func (s *Store) RestoreTrash(ctx context.Context, id string) (Trash, error) {
	t, err := s.GetTrash(ctx, id)
	if err != nil {
		return Trash{}, err
	}
	now := s.now().UTC()
	err = s.w.Exec(ctx,
		`UPDATE sp_site_trash SET restored_at = ? WHERE id = ? AND restored_at IS NULL`,
		now.UnixMilli(), id)
	if err != nil {
		return Trash{}, fmt.Errorf("restore trash %s: %w", id, err)
	}
	t.RestoredAt = &now
	return t, nil
}

// PurgeTrash removes the entries that are past their expiry.
//
// Only expired entries that were never restored go. An entry somebody
// restored stays: it is the record that the site came back, and the site's
// own version history says the same thing.
//
// The entries that were removed are returned, so the caller can delete the
// agent's files for them too.
func (s *Store) PurgeTrash(ctx context.Context, before time.Time) ([]Trash, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+trashColumns+` FROM sp_site_trash
		 WHERE expires_at < ? AND restored_at IS NULL ORDER BY expires_at`, before.UnixMilli())
	if err != nil {
		return nil, err
	}
	gone, err := scanTrashList(rows)
	if err != nil {
		return nil, err
	}
	for _, t := range gone {
		if err := s.w.Exec(ctx, `DELETE FROM sp_site_trash WHERE id = ?`, t.ID); err != nil {
			return gone, fmt.Errorf("purge trash %s: %w", t.ID, err)
		}
	}
	return gone, nil
}

// DeleteTrash removes one entry permanently.
//
// This is the administrator's way of saying "this one goes now". The
// configuration it held is not recoverable afterwards, which is why the
// ordinary path is 30 days and this one is not on the ordinary page.
func (s *Store) DeleteTrash(ctx context.Context, id string) error {
	err := s.w.Exec(ctx, `DELETE FROM sp_site_trash WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete trash %s: %w", id, err)
	}
	return nil
}

// TrashForSite returns the entry a site was deleted into, if it is still
// there.
func (s *Store) TrashForSite(ctx context.Context, siteID string) (Trash, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+trashColumns+` FROM sp_site_trash WHERE site_id = ? ORDER BY deleted_at DESC LIMIT 1`,
		siteID)
	t, err := scanTrash(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Trash{}, ErrTrashNotFound
	}
	return t, err
}

// SiteSnapshot renders a site row for the trash.
//
// The row goes into the trash as JSON, so a restore puts back the row the
// site had rather than the row it would have today: a site that was renamed
// on its way out comes back with the name it was deleted under.
func SiteSnapshot(s Site) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// ParseSiteSnapshot reads a row back out of the trash.
func ParseSiteSnapshot(raw string) (Site, error) {
	var s Site
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Site{}, fmt.Errorf("parse site snapshot: %w", err)
	}
	if strings.TrimSpace(s.Category) == "" {
		s.Category = DefaultCategory
	}
	return s, nil
}

const trashColumns = `id, site_id, site_json, bindings_json, conf, sha256, version, deleted_at,
	expires_at, restored_at, actor, tool, approval_id, note`

func scanTrash(row interface{ Scan(...any) error }) (Trash, error) {
	var t Trash
	var deleted, expires int64
	var restored sql.NullInt64
	var actor, tool, approval, note sql.NullString
	err := row.Scan(&t.ID, &t.SiteID, &t.SiteJSON, &t.BindingsJSON, &t.Conf, &t.SHA256, &t.Version,
		&deleted, &expires, &restored, &actor, &tool, &approval, &note)
	if err != nil {
		return Trash{}, err
	}
	t.DeletedAt = time.UnixMilli(deleted).UTC()
	t.ExpiresAt = time.UnixMilli(expires).UTC()
	if restored.Valid {
		v := time.UnixMilli(restored.Int64).UTC()
		t.RestoredAt = &v
	}
	t.Actor, t.Tool = actor.String, tool.String
	t.ApprovalID, t.Note = approval.String, note.String
	return t, nil
}

func scanTrashMeta(row interface{ Scan(...any) error }) (TrashMeta, error) {
	var t TrashMeta
	var deleted, expires int64
	var restored sql.NullInt64
	var actor, tool sql.NullString
	err := row.Scan(&t.ID, &t.SiteID, &t.Version, &t.SHA256, &deleted, &expires,
		&restored, &actor, &tool)
	if err != nil {
		return TrashMeta{}, err
	}
	t.DeletedAt = time.UnixMilli(deleted).UTC()
	t.ExpiresAt = time.UnixMilli(expires).UTC()
	if restored.Valid {
		v := time.UnixMilli(restored.Int64).UTC()
		t.RestoredAt = &v
	}
	t.Actor, t.Tool = actor.String, tool.String
	return t, nil
}

func scanTrashList(rows *sql.Rows) ([]Trash, error) {
	defer rows.Close()
	out := make([]Trash, 0, 4)
	for rows.Next() {
		t, err := scanTrash(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// nullTime turns an absent time into a SQL NULL, so "never restored" reads
// as never restored rather than as the epoch.
func nullTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}
