package siterepo

// sp_site_versions: every rendered configuration a site ever had and the state
// it ended in. A version row is immutable once written; a rollback records a
// new state, it never rewrites the configuration bytes. The number is per site
// and strictly increasing, allocated here from MAX(version)+1 rather than by a
// caller, so "version 3" always means the same bytes.
//
// The database enforces one `current` row per site with a partial unique index
// (0002_sites.sql). This file still writes supersede-then-promote in one
// transaction: the index would reject the second write of a pair that ran out
// of order, and a rejected commit is a state an operator has to clean up.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Version states. They are the schema's vocabulary (0002_sites.sql); the write
// paths here produce pending, current, superseded, rolled_back and failed.
const (
	StatusPending    = "pending"
	StatusCurrent    = "current"
	StatusSuperseded = "superseded"
	StatusRolledBack = "rolled_back"
	StatusTrashed    = "trashed"
	StatusMissing    = "missing"
	StatusFailed     = "failed"
)

// MaxVersionsPerSite is the retention the design fixed: the oldest superseded
// versions are pruned, the current one never goes.
const MaxVersionsPerSite = 20

// Version is one immutable snapshot of a site's rendered configuration. Conf
// is the whole file, not a diff: a restore has to put back exactly the bytes
// that were there.
type Version struct {
	SiteID          string
	Version         int
	Status          string
	Template        string
	TemplateVersion int
	Conf            string
	SHA256          string
	BaseVersion     int
	Actor           string
	Tool            string
	ApprovalID      string
	Note            string
	CreatedAt       time.Time
	CommittedAt     *time.Time
}

// VersionMeta is a version without its configuration: a list of twenty
// versions must not carry twenty whole files.
type VersionMeta struct {
	SiteID          string
	Version         int
	Status          string
	Template        string
	TemplateVersion int
	SHA256          string
	BaseVersion     int
	Actor           string
	Tool            string
	ApprovalID      string
	Note            string
	CreatedAt       time.Time
	CommittedAt     *time.Time
}

// Meta drops the configuration.
func (v Version) Meta() VersionMeta {
	return VersionMeta{
		SiteID: v.SiteID, Version: v.Version, Status: v.Status,
		Template: v.Template, TemplateVersion: v.TemplateVersion,
		SHA256: v.SHA256, BaseVersion: v.BaseVersion, Actor: v.Actor,
		Tool: v.Tool, ApprovalID: v.ApprovalID, Note: v.Note,
		CreatedAt: v.CreatedAt, CommittedAt: v.CommittedAt,
	}
}

const versionColumns = `site_id, version, status, template, template_version, conf,
	sha256, base_version, actor, tool, approval_id, note, created_at, committed_at`

const versionMetaColumns = `site_id, version, status, template, template_version,
	sha256, base_version, actor, tool, approval_id, note, created_at, committed_at`

// CreatePending writes a new pending version and returns it with the number the
// database allocated.
//
// The caller supplies the bytes and provenance (base version, actor, tool,
// approval id); the status is forced to pending, the number is ignored if set,
// and a missing sha256 is computed from the configuration so a version can
// never be found by content under a digest of different bytes. A duplicate
// number is ErrExists.
func (r *Repo) CreatePending(ctx context.Context, v Version) (Version, error) {
	if v.SiteID == "" {
		return Version{}, errors.New("siterepo: create pending version: site id is required")
	}
	if v.Template == "" {
		v.Template = DefaultTemplate
	}
	if v.TemplateVersion <= 0 {
		v.TemplateVersion = DefaultTemplateVersion
	}
	if v.SHA256 == "" && v.Conf != "" {
		v.SHA256 = ContentSHA256(v.Conf)
	}
	v.Status = StatusPending
	created := r.nowMillis()
	if !v.CreatedAt.IsZero() {
		created = v.CreatedAt.UTC().UnixMilli()
	}

	err := r.inTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) + 1 FROM sp_site_versions WHERE site_id = ?`,
			v.SiteID).Scan(&v.Version); err != nil {
			return fmt.Errorf("create pending version for %s: %w", v.SiteID, err)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sp_site_versions
				(site_id, version, status, template, template_version, conf, sha256,
				 base_version, actor, tool, approval_id, note, created_at, committed_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,NULL)`,
			v.SiteID, v.Version, v.Status, v.Template, v.TemplateVersion, v.Conf,
			v.SHA256, v.BaseVersion, v.Actor, v.Tool, nullText(v.ApprovalID),
			nullText(v.Note), created)
		if err != nil {
			return fmt.Errorf("create pending version for %s: %w", v.SiteID, classifyWrite(err))
		}
		return nil
	})
	if err != nil {
		return Version{}, err
	}
	v.CreatedAt = millis(created)
	return v, nil
}

// ContentSHA256 is the digest a version row carries: the digest of the
// configuration bytes, so a reader can tell whether the file on disk is still
// the one the row describes.
func ContentSHA256(conf string) string {
	sum := sha256.Sum256([]byte(conf))
	return hex.EncodeToString(sum[:])
}

// CommitVersion promotes one pending version to current and points the site
// row at it, in one transaction: the old current becomes superseded, the
// pending row becomes current, and sp_sites.version becomes the committed
// number.
//
// Why the resource version is conditional: this commit is the write that makes
// the change visible only when the site row still points at an older version.
// CreateSite writes version 1 and the first commit confirms version 1, so a
// creation is one observable write and keeps resource_version 1 (P3b-3); an
// update has already moved the row through UpdateSiteWithVersion, and the
// commit confirms the number that is there, so the update is one bump and not
// two. A commit that does move the row (a restore, or a recovered pending
// change) bumps it here.
//
// A version that is missing is ErrNotFound; one that is not pending (already
// current, rolled back, failed) is ErrConflict, and the transaction rolls back
// so the old current stays current.
func (r *Repo) CommitVersion(ctx context.Context, siteID string, version int) (Site, error) {
	var out Site
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		now := r.nowMillis()
		if err := requireStatus(ctx, tx, siteID, version, StatusPending, "commit"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE sp_site_versions SET status = ?
			  WHERE site_id = ? AND status = ?`,
			StatusSuperseded, siteID, StatusCurrent); err != nil {
			return fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
		}

		res, err := tx.ExecContext(ctx,
			`UPDATE sp_site_versions SET status = ?, committed_at = ?
			  WHERE site_id = ? AND version = ? AND status = ?`,
			StatusCurrent, now, siteID, version, StatusPending)
		if err != nil {
			return fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
		}
		if n == 0 {
			// requireStatus saw pending; the row moved under a single-writer
			// transaction, which means something is wrong with the database
			// rather than with the caller. Report it as a conflict anyway.
			return fmt.Errorf("commit version %d of %s: row changed during commit: %w",
				version, siteID, ErrConflict)
		}

		var rowVersion int
		err = tx.QueryRowContext(ctx,
			`SELECT version FROM sp_sites WHERE id = ?`, siteID).Scan(&rowVersion)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("commit version %d of %s: site: %w", version, siteID, ErrNotFound)
		case err != nil:
			return fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
		}
		bump := 0
		if rowVersion != version {
			bump = 1
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE sp_sites SET version = ?, resource_version = resource_version + ?,
			        updated_at = ? WHERE id = ?`,
			version, bump, now, siteID); err != nil {
			return fmt.Errorf("commit version %d of %s: %w", version, siteID, err)
		}
		out, err = getSite(ctx, tx, siteID)
		return err
	})
	if err != nil {
		return Site{}, err
	}
	return out, nil
}

// RollbackVersion records that a pending change failed and the old bytes are
// back. The row is kept as rolled_back, not deleted: "we tried this and it did
// not work" is what an operator asks about later. A note already on the row is
// kept; note only fills an empty one.
func (r *Repo) RollbackVersion(ctx context.Context, siteID string, version int, note string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE sp_site_versions SET status = ?, note = COALESCE(NULLIF(note, ''), ?)
		  WHERE site_id = ? AND version = ? AND status = ?`,
		StatusRolledBack, nullText(note), siteID, version, StatusPending)
	if err != nil {
		return fmt.Errorf("roll back version %d of %s: %w", version, siteID, err)
	}
	return r.requirePending(ctx, res, siteID, version, "roll back")
}

// MarkFailed records a pending change whose outcome could not be decided. Like
// RollbackVersion it only moves a pending row; deciding that an applied change
// failed belongs to the reconciler, which can see the file.
func (r *Repo) MarkFailed(ctx context.Context, siteID string, version int, note string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE sp_site_versions SET status = ?, note = COALESCE(NULLIF(note, ''), ?)
		  WHERE site_id = ? AND version = ? AND status = ?`,
		StatusFailed, nullText(note), siteID, version, StatusPending)
	if err != nil {
		return fmt.Errorf("mark version %d of %s failed: %w", version, siteID, err)
	}
	return r.requirePending(ctx, res, siteID, version, "mark failed")
}

// requirePending turns "the guarded UPDATE matched nothing" into ErrNotFound or
// ErrConflict.
func (r *Repo) requirePending(ctx context.Context, res sql.Result, siteID string, version int, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return requireStatus(ctx, r.db, siteID, version, StatusPending, what)
	}
	return nil
}

// requireStatus names why a write could not start from the state it needs:
// ErrNotFound when the row is gone, ErrConflict when it is in another state.
func requireStatus(ctx context.Context, q queryer, siteID string, version int, want, what string) error {
	var status string
	err := q.QueryRowContext(ctx,
		`SELECT status FROM sp_site_versions WHERE site_id = ? AND version = ?`,
		siteID, version).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%s version %d of %s: %w", what, version, siteID, ErrNotFound)
	case err != nil:
		return fmt.Errorf("%s version %d of %s: %w", what, version, siteID, err)
	}
	if status != want {
		return fmt.Errorf("%s version %d of %s: version is %s, want %s: %w",
			what, version, siteID, status, want, ErrConflict)
	}
	return nil
}
