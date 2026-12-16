package agentcore

// P3c: the create-time retention prune.
//
// A site keeps siteBackupKeep live backups. The POST that creates one calls
// this after its ready row is inserted: the newest keep rows survive, the older
// ones are retired and their archives removed. Retention is housekeeping, so a
// prune failure is a warning in the agent log and never changes the 201 the
// caller already earned; the next successful create tries again.
//
// A row is retired before its archive is unlinked, the same order DELETE uses.
// The row is the record that the bytes existed, and a process that dies between
// the two steps leaves a retired row and a stray file, which a later operator
// can see, rather than a live row pointing at bytes nobody can find. Unlinking
// is best effort: an archive that cannot be removed, or is already gone because
// an operator pruned state/backups by hand, does not undo the retirement.
//
// ListBackups already answers newest first. Rows that are already retired
// (state=deleted or a deleted_at stamp) are skipped, so they neither count
// against keep nor get a second delete attempt.

import (
	"context"
	"errors"
	"fmt"
	"os"

	"saopanel/internal/core/siterepo"
)

// siteBackupKeep is the per-site retention target (§3.6, plan 15). It is a
// constant, not a request option: retention is the agent's policy, and a caller
// must not be able to keep an unbounded catalogue by asking nicely.
const siteBackupKeep = 7

// pruneSiteBackups retires the oldest live backups of one site until keep
// remain, and returns how many rows this call retired. A non-positive keep means
// the default, because "keep 0" from an unset option must not mean "delete every
// backup".
//
// The returned error reports rows that could not be retired; archives that
// could not be unlinked are only logged, because the row is already retired and
// the file is the disposable half of the pair. The caller decides what an error
// means: the create handler warns and still answers 201.
func (s *APIServer) pruneSiteBackups(ctx context.Context, repo *siterepo.Repo,
	siteID string, keep int) (int, error) {
	if keep <= 0 {
		keep = siteBackupKeep
	}
	all, err := repo.ListBackups(ctx, siteID)
	if err != nil {
		return 0, fmt.Errorf("list backups of %s for prune: %w", siteID, err)
	}
	live := make([]siterepo.Backup, 0, len(all))
	for _, b := range all {
		if b.State != siterepo.BackupDeleted && b.DeletedAt == nil {
			live = append(live, b)
		}
	}
	if len(live) <= keep {
		return 0, nil
	}

	retired := 0
	var failures []error
	for _, b := range live[keep:] {
		if err := repo.DeleteBackup(ctx, b.ID); err != nil {
			failures = append(failures, fmt.Errorf("retire backup %s: %w", b.ID, err))
			continue
		}
		retired++
		s.removePrunedSiteBackup(b)
	}
	return retired, errors.Join(failures...)
}

// removePrunedSiteBackup deletes the archive of a row this prune just retired.
// Best effort: the row is already gone from the catalogue, so an unlink failure
// is a warning for the operator and the prune keeps going. A missing archive is
// the normal case when state/backups was pruned by hand.
func (s *APIServer) removePrunedSiteBackup(b siterepo.Backup) {
	if b.Path == "" {
		return
	}
	if err := os.Remove(b.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("agent api: site backup prune left an archive",
			"id", b.ID, "path", b.Path, "err", err)
	}
}
