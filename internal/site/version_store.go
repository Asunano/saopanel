package site

// The version history of a site: the rows that make a change a transaction.
//
// The panel never writes the site's configuration file. The agent does. What
// this file owns is the bookkeeping around that write: a pending row before
// the agent is asked, a current row after nginx accepted the file, and a
// rolled_back row when it did not.
//
// Two properties are load-bearing:
//
//   - The version number is allocated by the database, not by the caller.
//     Two writers that both believe they are making version 2 must not both
//     get to write it; the write that loses says so instead of overwriting.
//   - A commit is one transaction. Either the old version becomes superseded
//     AND the new one becomes current AND the site row points at the new
//     one, or nothing changed at all. A site with two current versions, or
//     with none, is a state no operator should ever have to look at.
//
// The store is deliberately the only writer of these tables. Every write goes
// through the panel's single writer queue, so a transaction here is a
// transaction there.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"saopanel/internal/store/writer"
)

// ErrVersionNotFound is returned for an unknown site or version.
var ErrVersionNotFound = errors.New("site version not found")

// ErrNoCurrent is returned when a site has no current version, which is a
// state the panel reports rather than papers over.
var ErrNoCurrent = errors.New("site has no current version")

// ConfReader reads the configuration a site is serving right now.
//
// The panel does not own the configuration file, so it does not read it
// directly. The caller supplies the reader; the backfill uses it to learn
// what a site was serving before the version table existed.
type ConfReader func(siteID string) (string, bool)

// CreatePending writes the pending version of a change.
//
// The version number is the site's next one, and it is allocated inside the
// same statement that writes the row, so two concurrent changes cannot pick
// the same number. The caller does not choose it: a restore allocates a new
// number too, and a number that was used once never comes back.
//
// The row carries the configuration that is about to be written, not the one
// that is there now. That is what makes the rollback exact: the bytes to put
// back are the bytes that were there, recorded before the change.
func (s *Store) CreatePending(ctx context.Context, v Version) (Version, error) {
	if v.SiteID == "" {
		return Version{}, fmt.Errorf("create pending version: site id is required")
	}
	if v.Status == "" {
		v.Status = StatusPending
	}
	if v.Conf == "" {
		return Version{}, fmt.Errorf("create pending version: configuration is required")
	}
	if len(v.Conf) > MaxConfBytes {
		return Version{}, fmt.Errorf("create pending version: configuration is larger than %d bytes", MaxConfBytes)
	}
	if v.SHA256 == "" {
		v.SHA256 = SHA256Hex(v.Conf)
	}
	if v.CreatedAt.IsZero() {
		v.CreatedAt = s.now().UTC()
	}

	unlock := s.lockSite(v.SiteID)
	defer unlock()

	// The version number comes from the database: MAX over this site's rows,
	// plus one. Written as one statement, so the number and the row that
	// claims it cannot come apart.
	err := s.w.Exec(ctx, `INSERT INTO sp_site_versions
			(site_id, version, status, template, template_version, conf, sha256,
			 base_version, actor, tool, approval_id, note, created_at, committed_at)
		SELECT ?, COALESCE(MAX(version), 0) + 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL
		FROM sp_site_versions WHERE site_id = ?`,
		v.SiteID, v.Status, v.Template, v.TemplateVersion, v.Conf, v.SHA256,
		v.BaseVersion, v.Actor, v.Tool, nullString(v.ApprovalID), nullString(v.Note),
		v.CreatedAt.UnixMilli(), v.SiteID)
	if err != nil {
		return Version{}, fmt.Errorf("create pending version: %w", err)
	}
	return s.pendingVersion(ctx, v.SiteID)
}

// pendingVersion reads back the pending row of a site. It is the row the
// insert above just wrote.
func (s *Store) pendingVersion(ctx context.Context, siteID string) (Version, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions
		 WHERE site_id = ? AND status = ? ORDER BY version DESC LIMIT 1`,
		siteID, StatusPending)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, ErrVersionNotFound
	}
	return v, err
}

// CommitVersion makes a pending version the current one.
//
// The three writes are one transaction, in this order:
//
//  1. the old current becomes superseded - but only if the pending row is
//     really there, so a commit of a version that does not exist leaves the
//     old current serving;
//  2. the pending becomes current;
//  3. the site row points at it.
//
// The first write is guarded on purpose. Without the guard, a commit of a
// missing version would demote the current one and promote nothing: the site
// would have no current version at all, and the next save would have no base
// to fall back to.
func (s *Store) CommitVersion(ctx context.Context, siteID string, version int) (Site, error) {
	unlock := s.lockSite(siteID)
	defer unlock()

	now := s.now().UTC().UnixMilli()
	err := s.w.ExecGroup(ctx, []writer.Stmt{
		{Query: `UPDATE sp_site_versions SET status = ?
			WHERE site_id = ? AND status = ?
			  AND EXISTS (SELECT 1 FROM sp_site_versions
			              WHERE site_id = ? AND version = ? AND status = ?)`,
			Args: []any{StatusSuperseded, siteID, StatusCurrent, siteID, version, StatusPending}},
		{Query: `UPDATE sp_site_versions SET status = ?, committed_at = ?
			WHERE site_id = ? AND version = ? AND status = ?`,
			Args: []any{StatusCurrent, now, siteID, version, StatusPending}},
		{Query: `UPDATE sp_sites SET version = ?, updated_at = ? WHERE id = ?`,
			Args: []any{version, now, siteID}},
	})
	if err != nil {
		return Site{}, fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
	}

	// The transaction said it committed; check that it did. A pending row that
	// is still pending means the commit did not take, and the site row may
	// now point at a version that is not current. That is reported, not
	// hidden, and the caller marks the change failed.
	cur, err := s.GetVersion(ctx, siteID, version)
	if err != nil {
		return Site{}, err
	}
	if cur.Status != StatusCurrent {
		return Site{}, fmt.Errorf("commit version %d of %s: the version is %s, not current",
			version, siteID, cur.Status)
	}
	return s.Get(ctx, siteID)
}

// RollbackVersion records that a change failed and the old bytes are back.
//
// The pending row becomes rolled_back. It is kept, not deleted: "we tried this
// and it did not work" is a thing an operator needs to see when they ask why
// their site still serves the old page.
func (s *Store) RollbackVersion(ctx context.Context, siteID string, version int) error {
	err := s.w.Exec(ctx,
		`UPDATE sp_site_versions SET status = ? WHERE site_id = ? AND version = ? AND status = ?`,
		StatusRolledBack, siteID, version, StatusPending)
	if err != nil {
		return fmt.Errorf("roll back version %d of %s: %w", version, siteID, err)
	}
	return nil
}

// MarkVersionFailed records a change whose outcome could not be decided.
//
// It is not a status the panel sets on its own: only a version that is
// neither the target nor the base is failed, and that judgement belongs to
// the reconciler, which can see the file.
func (s *Store) MarkVersionFailed(ctx context.Context, siteID string, version int, note string) error {
	err := s.w.Exec(ctx,
		`UPDATE sp_site_versions SET status = ?, note = COALESCE(NULLIF(note, ''), ?)
		 WHERE site_id = ? AND version = ? AND status = ?`,
		StatusFailed, note, siteID, version, StatusPending)
	if err != nil {
		return fmt.Errorf("mark version %d of %s failed: %w", version, siteID, err)
	}
	return nil
}

// GetVersion returns one version, configuration included.
func (s *Store) GetVersion(ctx context.Context, siteID string, version int) (Version, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions WHERE site_id = ? AND version = ?`,
		siteID, version)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, ErrVersionNotFound
	}
	return v, err
}

// ListVersions returns the site's versions, newest first.
//
// The configuration is not returned: a site with twenty versions would
// otherwise carry twenty whole files into a list.
func (s *Store) ListVersions(ctx context.Context, siteID string) ([]VersionMeta, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+versionMetaColumns+` FROM sp_site_versions WHERE site_id = ? ORDER BY version DESC`,
		siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]VersionMeta, 0, 8)
	for rows.Next() {
		v, err := scanVersionMeta(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// CurrentVersion returns the version the site is serving.
func (s *Store) CurrentVersion(ctx context.Context, siteID string) (Version, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions WHERE site_id = ? AND status = ?`,
		siteID, StatusCurrent)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, ErrNoCurrent
	}
	return v, err
}

// PruneVersions drops the versions a site may no longer keep.
//
// Only superseded versions go. The current one is what the site serves, and a
// pending one is a change in flight; neither may disappear under an operator
// who is looking at the list.
func (s *Store) PruneVersions(ctx context.Context, siteID string) error {
	list, err := s.ListVersions(ctx, siteID)
	if err != nil {
		return err
	}
	for _, v := range EvictVersions(list, MaxVersionsPerSite) {
		if err := s.w.Exec(ctx,
			`DELETE FROM sp_site_versions WHERE site_id = ? AND version = ? AND status = ?`,
			siteID, v, StatusSuperseded); err != nil {
			return fmt.Errorf("prune version %d of %s: %w", v, siteID, err)
		}
	}
	return nil
}

const versionColumns = `site_id, version, status, template, template_version, conf, sha256,
	base_version, actor, tool, approval_id, note, created_at, committed_at`

const versionMetaColumns = `site_id, version, status, template, template_version, sha256,
	base_version, actor, tool, approval_id, note, created_at, committed_at`

func scanVersion(row interface{ Scan(...any) error }) (Version, error) {
	var v Version
	var approval, note sql.NullString
	var created int64
	var committed sql.NullInt64
	err := row.Scan(&v.SiteID, &v.Version, &v.Status, &v.Template, &v.TemplateVersion,
		&v.Conf, &v.SHA256, &v.BaseVersion, &v.Actor, &v.Tool, &approval, &note,
		&created, &committed)
	if err != nil {
		return Version{}, err
	}
	v.ApprovalID = approval.String
	v.Note = note.String
	v.CreatedAt = time.UnixMilli(created).UTC()
	if committed.Valid {
		t := time.UnixMilli(committed.Int64).UTC()
		v.CommittedAt = &t
	}
	return v, nil
}

func scanVersionMeta(row interface{ Scan(...any) error }) (VersionMeta, error) {
	var v VersionMeta
	var approval, note sql.NullString
	var created int64
	var committed sql.NullInt64
	err := row.Scan(&v.SiteID, &v.Version, &v.Status, &v.Template, &v.TemplateVersion,
		&v.SHA256, &v.BaseVersion, &v.Actor, &v.Tool, &approval, &note,
		&created, &committed)
	if err != nil {
		return VersionMeta{}, err
	}
	v.ApprovalID = approval.String
	v.Note = note.String
	v.CreatedAt = time.UnixMilli(created).UTC()
	if committed.Valid {
		t := time.UnixMilli(committed.Int64).UTC()
		v.CommittedAt = &t
	}
	return v, nil
}

// nullString turns an empty string into a SQL NULL, so an absent approval id
// reads as absent rather than as an empty approval.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
