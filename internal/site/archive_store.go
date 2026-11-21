package site

// The two things S2 needs from the store that the version table does not
// have yet: the list of changes that were started and never finished, and the
// delete that has to be atomic across three tables.
//
// They live apart from version_store.go because the 400-line budget does not
// hold them, and because they are a different kind of question: version_store
// answers "what happened to this version", this file answers "what is still
// unfinished" and "what happens when a site is deleted".

import (
	"context"
	"errors"
	"fmt"

	"saopanel/internal/store/writer"
)

// ListPending returns the changes that were started and never finished, for
// every site.
//
// This is the crash-recovery routine's question. A panel that was killed
// between writing the configuration and recording the outcome leaves a
// pending row behind, and nobody is going to tell the panel about it: the
// process that would have told it is gone.
//
// The configuration comes with the list, because the reconciler has to write
// it out again. A pending row without its bytes is a question with no answer.
func (s *Store) ListPending(ctx context.Context) ([]Version, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions WHERE status = ? ORDER BY created_at`,
		StatusPending)
	if err != nil {
		return nil, fmt.Errorf("list pending versions: %w", err)
	}
	defer rows.Close()
	out := make([]Version, 0, 4)
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ArchiveSite retires a site: it marks the version that was serving as
// trashed, and removes the row.
//
// The trash entry is written by the caller, before the archive happens, and
// this method does not write it again: sp_site_trash.id is a primary key, and
// a second insert of the same id is a unique violation on a real database.
// The caller owns the entry because the caller is the one that knows what the
// site looked like - its name, its domains, its root - and because the entry
// has to exist before the configuration is moved, so that a crash in between
// leaves something to reconcile.
//
// The two writes that are left - mark the version trashed, remove the row -
// are one transaction, because they are one fact. A delete that removed the
// row and then failed to mark the version would leave a site with no row and
// a version that claims to be current.
//
// The trash entry is checked for existence first: a row removal without the
// entry that describes it would leave a deleted site that nobody can restore.
func (s *Store) ArchiveSite(ctx context.Context, siteID, trashID string) error {
	if siteID == "" {
		return fmt.Errorf("archive site: site id is required")
	}
	if trashID == "" {
		return fmt.Errorf("archive site: trash id is required")
	}
	unlock := s.lockSite(siteID)
	defer unlock()

	// The trash entry must be there. It was written before the configuration
	// was archived, and its absence means the delete is not the one this
	// method was asked to finish.
	var have int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sp_site_trash WHERE id = ? AND site_id = ?`,
		trashID, siteID).Scan(&have)
	if err != nil {
		return fmt.Errorf("archive site %s: %w", siteID, err)
	}
	if have == 0 {
		return fmt.Errorf("archive site %s: %w", siteID, ErrTrashEntryMissing)
	}

	err = s.w.ExecGroup(ctx, []writer.Stmt{
		{Query: `UPDATE sp_site_versions SET status = ?
			WHERE site_id = ? AND status = ?`,
			Args: []any{StatusTrashed, siteID, StatusCurrent}},
		{Query: `DELETE FROM sp_sites WHERE id = ?`,
			Args: []any{siteID}},
	})
	if err != nil {
		return fmt.Errorf("archive site %s: %w", siteID, err)
	}
	// The transaction said it committed; check that the row is gone. A site
	// that is still there after a delete means the configuration went to the
	// trash while the row did not go anywhere, and the caller has to put the
	// configuration back.
	var left int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sp_sites WHERE id = ?`, siteID).Scan(&left)
	if err != nil {
		return fmt.Errorf("archive site %s: %w", siteID, err)
	}
	if left != 0 {
		return fmt.Errorf("archive site %s: %w", siteID, ErrSiteStillThere)
	}
	return nil
}

// ErrTrashEntryMissing is returned when the trash entry a delete was supposed
// to leave behind is not there.
//
// It is a separate error because the caller has to react differently: the
// delete did not happen, and the configuration is either still in place or
// already in the trash, and only the caller knows which.
var ErrTrashEntryMissing = errors.New("the trash entry is missing")

// ErrSiteStillThere is returned when an archive did not remove the row.
//
// It is a separate error from a plain failure because the caller has to react
// differently: a site that is still there after a delete means the file went
// to the trash while the row did not go anywhere, and the file has to come
// back.
var ErrSiteStillThere = errors.New("the site row was not removed")
