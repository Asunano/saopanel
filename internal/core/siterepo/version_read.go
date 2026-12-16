package siterepo

// Reads over sp_site_versions: the version history, one version with its
// configuration, the reconcile loop's pending list, and retention.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GetVersion returns one version, configuration included.
func (r *Repo) GetVersion(ctx context.Context, siteID string, version int) (Version, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions WHERE site_id = ? AND version = ?`,
		siteID, version)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, fmt.Errorf("version %d of %s: %w", version, siteID, ErrNotFound)
	}
	if err != nil {
		return Version{}, fmt.Errorf("get version %d of %s: %w", version, siteID, err)
	}
	return v, nil
}

// ListVersions returns the site's versions newest first, without configuration
// bytes.
func (r *Repo) ListVersions(ctx context.Context, siteID string) ([]VersionMeta, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+versionMetaColumns+` FROM sp_site_versions
		  WHERE site_id = ? ORDER BY version DESC`, siteID)
	if err != nil {
		return nil, fmt.Errorf("list versions of %s: %w", siteID, err)
	}
	defer rows.Close()

	out := make([]VersionMeta, 0, 8)
	for rows.Next() {
		var (
			v              VersionMeta
			approval, note sql.NullString
			created        int64
			committed      sql.NullInt64
		)
		if err := rows.Scan(&v.SiteID, &v.Version, &v.Status, &v.Template,
			&v.TemplateVersion, &v.SHA256, &v.BaseVersion, &v.Actor, &v.Tool,
			&approval, &note, &created, &committed); err != nil {
			return nil, fmt.Errorf("list versions of %s: %w", siteID, err)
		}
		v.ApprovalID = approval.String
		v.Note = note.String
		v.CreatedAt = millis(created)
		v.CommittedAt = timeOrNil(committed)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list versions of %s: %w", siteID, err)
	}
	return out, nil
}

// ListPending returns every pending version on the node, oldest first. It is
// the reconcile loop's question: a process that died between "pending" and
// "commit" leaves rows nobody else will report.
func (r *Repo) ListPending(ctx context.Context) ([]Version, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+versionColumns+` FROM sp_site_versions
		  WHERE status = ? ORDER BY created_at, site_id, version`, StatusPending)
	if err != nil {
		return nil, fmt.Errorf("list pending versions: %w", err)
	}
	defer rows.Close()

	out := make([]Version, 0, 4)
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("list pending versions: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list pending versions: %w", err)
	}
	return out, nil
}

// Prune drops superseded versions beyond keep (MaxVersionsPerSite when keep is
// zero). The current version is what the site serves and a pending one is a
// change in flight; neither is ever a candidate. Oldest superseded go first.
func (r *Repo) Prune(ctx context.Context, siteID string, keep int) error {
	if keep <= 0 {
		keep = MaxVersionsPerSite
	}
	list, err := r.ListVersions(ctx, siteID)
	if err != nil {
		return err
	}
	if len(list) <= keep {
		return nil
	}
	// list is newest first; walk from the oldest end and take only superseded.
	excess := len(list) - keep
	drop := make([]int, 0, excess)
	for i := len(list) - 1; i >= 0 && excess > 0; i-- {
		if list[i].Status == StatusSuperseded {
			drop = append(drop, list[i].Version)
			excess--
		}
	}
	if len(drop) == 0 {
		return nil
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		for _, v := range drop {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM sp_site_versions
				  WHERE site_id = ? AND version = ? AND status = ?`,
				siteID, v, StatusSuperseded); err != nil {
				return fmt.Errorf("prune version %d of %s: %w", v, siteID, err)
			}
		}
		return nil
	})
}

func scanVersion(sc scanner) (Version, error) {
	var (
		v              Version
		approval, note sql.NullString
		created        int64
		committed      sql.NullInt64
	)
	if err := sc.Scan(&v.SiteID, &v.Version, &v.Status, &v.Template,
		&v.TemplateVersion, &v.Conf, &v.SHA256, &v.BaseVersion, &v.Actor,
		&v.Tool, &approval, &note, &created, &committed); err != nil {
		return Version{}, err
	}
	v.ApprovalID = approval.String
	v.Note = note.String
	v.CreatedAt = millis(created)
	v.CommittedAt = timeOrNil(committed)
	return v, nil
}
