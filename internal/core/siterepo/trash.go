package siterepo

// sp_site_trash: a deleted site's row snapshot and configuration, kept so a
// mis-click can be undone. The web root is never part of this: it was never the
// database's to delete, and a restored site finds its files exactly where they
// were. The configuration bytes in the trash directory on disk are the caller's
// responsibility; this table is the index and the snapshot.
//
// The 30 days are measured from the deletion, not from the last time anybody
// looked, so an entry nobody opens still expires.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// MaxTrashDays is the retention the design fixed.
const MaxTrashDays = 30

// Trash is one deleted site.
type Trash struct {
	ID         string
	SiteID     string
	SiteJSON   string // sp_sites row snapshot at delete time, JSON
	Conf       string // rendered configuration at delete time
	SHA256     string
	Version    int // configuration version captured at delete time
	DeletedAt  time.Time
	ExpiresAt  time.Time
	RestoredAt *time.Time
	Actor      string
	Tool       string
	ApprovalID string
	Note       string
}

// TrashMeta is a trash entry without the snapshot and the configuration: what
// the list page needs.
type TrashMeta struct {
	ID         string
	SiteID     string
	Version    int
	SHA256     string
	DeletedAt  time.Time
	ExpiresAt  time.Time
	RestoredAt *time.Time
	Actor      string
	Tool       string
}

// Meta drops the payload.
func (t Trash) Meta() TrashMeta {
	return TrashMeta{
		ID: t.ID, SiteID: t.SiteID, Version: t.Version, SHA256: t.SHA256,
		DeletedAt: t.DeletedAt, ExpiresAt: t.ExpiresAt,
		RestoredAt: t.RestoredAt, Actor: t.Actor, Tool: t.Tool,
	}
}

// Restored reports whether the site came back out of the trash.
func (t Trash) Restored() bool { return t.RestoredAt != nil && !t.RestoredAt.IsZero() }

// Expired reports whether the entry is past its window and still waiting. A
// restored entry is never expired: the row stays only as the record that it was
// taken back out.
func (t Trash) Expired(now time.Time) bool {
	return !t.Restored() && now.After(t.ExpiresAt)
}

const trashColumns = `id, site_id, site_json, conf, sha256, version, deleted_at,
	expires_at, restored_at, actor, tool, approval_id, note`

// InsertTrash records a deleted site.
//
// The expiry is computed here from the deletion time so it cannot depend on a
// later caller remembering to compute it. site_json is required: an entry
// without the row snapshot cannot be restored or audited, and writing one would
// be a row that looks recoverable and is not.
func (r *Repo) InsertTrash(ctx context.Context, t Trash) error {
	switch {
	case t.ID == "":
		return errors.New("siterepo: insert trash: id is required")
	case t.SiteID == "":
		return errors.New("siterepo: insert trash: site id is required")
	case t.SiteJSON == "":
		return errors.New("siterepo: insert trash: site_json is required")
	}
	if t.DeletedAt.IsZero() {
		t.DeletedAt = millis(r.nowMillis())
	}
	if t.ExpiresAt.IsZero() {
		t.ExpiresAt = t.DeletedAt.AddDate(0, 0, MaxTrashDays)
	}
	if t.SHA256 == "" && t.Conf != "" {
		t.SHA256 = ContentSHA256(t.Conf)
	}

	_, err := r.db.ExecContext(ctx, `INSERT INTO sp_site_trash
			(id, site_id, site_json, conf, sha256, version, deleted_at, expires_at,
			 restored_at, actor, tool, approval_id, note)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.SiteID, t.SiteJSON, t.Conf, t.SHA256, t.Version,
		t.DeletedAt.UTC().UnixMilli(), t.ExpiresAt.UTC().UnixMilli(),
		nullTime(t.RestoredAt), nullText(t.Actor), nullText(t.Tool),
		nullText(t.ApprovalID), nullText(t.Note))
	if err != nil {
		return fmt.Errorf("insert trash %s: %w", t.ID, classifyWrite(err))
	}
	return nil
}

// GetTrash returns one entry with its snapshot and configuration.
func (r *Repo) GetTrash(ctx context.Context, id string) (Trash, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+trashColumns+` FROM sp_site_trash WHERE id = ?`, id)
	t, err := scanTrash(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Trash{}, fmt.Errorf("trash %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Trash{}, fmt.Errorf("get trash %s: %w", id, err)
	}
	return t, nil
}

// ListTrash returns every entry, newest deletion first, without payloads.
func (r *Repo) ListTrash(ctx context.Context) ([]TrashMeta, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, site_id, version, sha256, deleted_at, expires_at, restored_at, actor, tool
		   FROM sp_site_trash ORDER BY deleted_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list trash: %w", err)
	}
	defer rows.Close()

	out := make([]TrashMeta, 0, 8)
	for rows.Next() {
		var (
			t                TrashMeta
			deleted, expires int64
			restored         sql.NullInt64
			actor, tool      sql.NullString
		)
		if err := rows.Scan(&t.ID, &t.SiteID, &t.Version, &t.SHA256, &deleted,
			&expires, &restored, &actor, &tool); err != nil {
			return nil, fmt.Errorf("list trash: %w", err)
		}
		t.DeletedAt = millis(deleted)
		t.ExpiresAt = millis(expires)
		t.RestoredAt = timeOrNil(restored)
		t.Actor = actor.String
		t.Tool = tool.String
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list trash: %w", err)
	}
	return out, nil
}

// ListUnrestored returns the entries nobody took back out, oldest deletion
// first, with payloads. It is the recovery routine's question: a delete that
// died half way leaves an entry behind and no later process will mention it.
func (r *Repo) ListUnrestored(ctx context.Context) ([]Trash, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+trashColumns+` FROM sp_site_trash
		  WHERE restored_at IS NULL ORDER BY deleted_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list unrestored trash: %w", err)
	}
	defer rows.Close()

	out := make([]Trash, 0, 4)
	for rows.Next() {
		t, err := scanTrash(rows)
		if err != nil {
			return nil, fmt.Errorf("list unrestored trash: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list unrestored trash: %w", err)
	}
	return out, nil
}

// MarkRestored stamps the entry as taken back out. Restoring twice is
// ErrConflict, not a silent second success: the second caller would otherwise
// believe it re-created a site it did not.
func (r *Repo) MarkRestored(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE sp_site_trash SET restored_at = ?
		  WHERE id = ? AND restored_at IS NULL`, r.nowMillis(), id)
	if err != nil {
		return fmt.Errorf("mark trash %s restored: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark trash %s restored: %w", id, err)
	}
	if n > 0 {
		return nil
	}

	var restored sql.NullInt64
	err = r.db.QueryRowContext(ctx,
		`SELECT restored_at FROM sp_site_trash WHERE id = ?`, id).Scan(&restored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("mark trash %s restored: %w", id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("mark trash %s restored: %w", id, err)
	}
	if restored.Valid {
		return fmt.Errorf("mark trash %s restored: already restored: %w", id, ErrConflict)
	}
	// The row exists and restored_at is NULL yet the guarded UPDATE matched
	// nothing: report the write as failed rather than pretending it happened.
	return fmt.Errorf("mark trash %s restored: %w", id, ErrConflict)
}

// Purge removes one entry and returns what it held, so the caller can delete
// the trash directory and configuration file that belonged to it. The read and
// the delete are one transaction: a purge that returned a snapshot for rows it
// did not remove would make the caller delete files another writer still
// references.
func (r *Repo) Purge(ctx context.Context, id string) (Trash, error) {
	var out Trash
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx,
			`SELECT `+trashColumns+` FROM sp_site_trash WHERE id = ?`, id)
		t, err := scanTrash(row)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("purge trash %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("purge trash %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM sp_site_trash WHERE id = ?`, id); err != nil {
			return fmt.Errorf("purge trash %s: %w", id, err)
		}
		out = t
		return nil
	})
	if err != nil {
		return Trash{}, err
	}
	return out, nil
}

// DeleteTrash forgets one entry without returning it, for the sweep that has
// already removed the files and only needs the row gone.
func (r *Repo) DeleteTrash(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sp_site_trash WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete trash %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete trash %s: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("delete trash %s: %w", id, ErrNotFound)
	}
	return nil
}

func scanTrash(sc scanner) (Trash, error) {
	var (
		t                           Trash
		deleted, expires            int64
		restored                    sql.NullInt64
		actor, tool, approval, note sql.NullString
	)
	if err := sc.Scan(&t.ID, &t.SiteID, &t.SiteJSON, &t.Conf, &t.SHA256,
		&t.Version, &deleted, &expires, &restored, &actor, &tool,
		&approval, &note); err != nil {
		return Trash{}, err
	}
	t.DeletedAt = millis(deleted)
	t.ExpiresAt = millis(expires)
	t.RestoredAt = timeOrNil(restored)
	t.Actor = actor.String
	t.Tool = tool.String
	t.ApprovalID = approval.String
	t.Note = note.String
	return t, nil
}
