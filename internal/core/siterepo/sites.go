package siterepo

// sp_sites: the current row of one site. A site is the row plus the version
// history (versions.go) and the trash shelf (trash.go); this file does not know
// about either. The fields mirror migrations/node/0002_sites.sql exactly.
//
// resource_version is the API's `version` (the number in the ETag) and Version
// is `config_version` (the version history's current number). They are not
// interchangeable: a metadata-only save moves the first and leaves the second
// alone, while a committed configuration moves both.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Defaults a new row gets when the caller left the field zero. They mirror
// 0002_sites.sql and internal/site's model, so a site created through this
// repository looks the same whether it arrived from the API or from a fixture.
const (
	DefaultListen          = 80
	DefaultRuntime         = "static"
	DefaultTemplate        = "static"
	DefaultTemplateVersion = 1
	DefaultCategory        = "默认分类"
)

// Site is one sp_sites row.
type Site struct {
	ID      string
	Name    string
	Domains []string // primary first; stored as a JSON array
	Root    string
	Runtime string
	Listen  int // DB listen_port
	Version int // DB version: the current configuration version
	// ResourceVersion is the DB resource_version: the concurrency version the
	// API calls `version` and the number in the ETag.
	ResourceVersion int
	Template        string
	TemplateVersion int
	TLS             bool
	ForceHTTPS      bool
	HSTS            bool
	PHPVersion      string
	Upstream        string
	Category        string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	NodeID          string
}

// siteColumns is the SELECT list of one sp_sites row. scanSite must match it.
const siteColumns = `id, name, domains, root, runtime, listen_port, version,
	resource_version, template, template_version, tls, force_https, hsts,
	php_version, upstream, category, created_at, updated_at, node_id`

// GetSite returns one site or wraps ErrNotFound.
func (r *Repo) GetSite(ctx context.Context, id string) (Site, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+siteColumns+` FROM sp_sites WHERE id = ?`, id)
	s, err := scanSite(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, fmt.Errorf("site %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Site{}, fmt.Errorf("get site %s: %w", id, err)
	}
	return s, nil
}

// ListSites returns every site, ordered by id. The order is the API's list
// order and the stable key two agent snapshots can be merged by.
func (r *Repo) ListSites(ctx context.Context) ([]Site, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+siteColumns+` FROM sp_sites ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list sites: %w", err)
	}
	defer rows.Close()

	out := make([]Site, 0, 8)
	for rows.Next() {
		s, err := scanSite(rows)
		if err != nil {
			return nil, fmt.Errorf("list sites: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sites: %w", err)
	}
	return out, nil
}

// CreateSite inserts a new site and returns the stored row.
//
// The row always starts at configuration version 1 and resource version 1, and
// its node_id is this repository's, whatever the caller put in rec.NodeID: the
// ownership column is not the caller's to choose (agent-data-ownership §2.8).
// A duplicate id is ErrExists, not a driver error.
func (r *Repo) CreateSite(ctx context.Context, rec Site) (Site, error) {
	if strings.TrimSpace(rec.ID) == "" {
		return Site{}, errors.New("siterepo: create site: id is required")
	}
	rec = withSiteDefaults(rec)
	now := r.nowMillis()
	created := now
	if !rec.CreatedAt.IsZero() {
		created = rec.CreatedAt.UTC().UnixMilli()
	}

	_, err := r.db.ExecContext(ctx, `INSERT INTO sp_sites
			(id, name, domains, root, runtime, listen_port, version, resource_version,
			 template, template_version, tls, force_https, hsts, php_version,
			 upstream, category, created_at, updated_at, node_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.ID, rec.Name, encodeDomains(rec.Domains), rec.Root, rec.Runtime, rec.Listen,
		1, 1, rec.Template, rec.TemplateVersion, boolInt(rec.TLS),
		boolInt(rec.ForceHTTPS), boolInt(rec.HSTS), rec.PHPVersion, rec.Upstream,
		rec.Category, created, now, r.nodeID)
	if err != nil {
		return Site{}, fmt.Errorf("create site %s: %w", rec.ID, classifyWrite(err))
	}
	return r.GetSite(ctx, rec.ID)
}

// RestoreSite inserts a site row from a trash snapshot, with the version
// numbers the caller computed instead of the 1/1 a create starts at.
//
// It is CreateSite with two differences: configVersion and resourceVersion are
// arguments, because a restored site continues the counters it had before it
// was deleted, and created_at is kept from the snapshot when the caller set it.
// Everything else stays the create's rule: the defaults are filled, node_id is
// this repository's, and a duplicate id is ErrExists rather than a raw driver
// error. The two counters must be positive: a row at version 0 would break the
// ETag and history invariants every other write relies on.
//
// This is the one write path that sets resource_version directly instead of
// incrementing it: a restore continues the counter the trash snapshot recorded,
// and the next observable write moves it from there.
func (r *Repo) RestoreSite(ctx context.Context, rec Site, configVersion, resourceVersion int) (Site, error) {
	if strings.TrimSpace(rec.ID) == "" {
		return Site{}, errors.New("siterepo: restore site: id is required")
	}
	if configVersion < 1 || resourceVersion < 1 {
		return Site{}, fmt.Errorf(
			"siterepo: restore site %s: versions must be positive (config %d, resource %d)",
			rec.ID, configVersion, resourceVersion)
	}
	rec = withSiteDefaults(rec)
	now := r.nowMillis()
	created := now
	if !rec.CreatedAt.IsZero() {
		created = rec.CreatedAt.UTC().UnixMilli()
	}

	_, err := r.db.ExecContext(ctx, `INSERT INTO sp_sites
			(id, name, domains, root, runtime, listen_port, version, resource_version,
			 template, template_version, tls, force_https, hsts, php_version,
			 upstream, category, created_at, updated_at, node_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.ID, rec.Name, encodeDomains(rec.Domains), rec.Root, rec.Runtime, rec.Listen,
		configVersion, resourceVersion, rec.Template, rec.TemplateVersion,
		boolInt(rec.TLS), boolInt(rec.ForceHTTPS), boolInt(rec.HSTS), rec.PHPVersion,
		rec.Upstream, rec.Category, created, now, r.nodeID)
	if err != nil {
		return Site{}, fmt.Errorf("restore site %s: %w", rec.ID, classifyWrite(err))
	}
	return r.GetSite(ctx, rec.ID)
}

// UpdateSiteWithVersion replaces the mutable columns of one site, guarded by
// the resource version the caller read.
//
// Both counters move: the row now describes the next configuration version and
// this write is observable to every client that holds an ETag. The guard is in
// the WHERE clause, so a stale caller cannot overwrite a newer row; zero rows
// affected means ErrVersionConflict (or ErrNotFound when the site is gone) and
// the row is left untouched.
func (r *Repo) UpdateSiteWithVersion(ctx context.Context, rec Site, expectedRV int) (Site, error) {
	if strings.TrimSpace(rec.ID) == "" {
		return Site{}, errors.New("siterepo: update site: id is required")
	}
	rec = withSiteDefaults(rec)
	now := r.nowMillis()

	var out Site
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE sp_sites SET
				name = ?, domains = ?, root = ?, runtime = ?, listen_port = ?,
				version = version + 1, resource_version = resource_version + 1,
				template = ?, template_version = ?, tls = ?, force_https = ?,
				hsts = ?, php_version = ?, upstream = ?, category = ?, updated_at = ?
			WHERE id = ? AND resource_version = ?`,
			rec.Name, encodeDomains(rec.Domains), rec.Root, rec.Runtime, rec.Listen,
			rec.Template, rec.TemplateVersion, boolInt(rec.TLS),
			boolInt(rec.ForceHTTPS), boolInt(rec.HSTS), rec.PHPVersion,
			rec.Upstream, rec.Category, now, rec.ID, expectedRV)
		if err != nil {
			return fmt.Errorf("update site %s: %w", rec.ID, classifyWrite(err))
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("update site %s: %w", rec.ID, err)
		}
		if n == 0 {
			return r.explainUpdateMiss(ctx, tx, rec.ID, expectedRV)
		}
		out, err = getSite(ctx, tx, rec.ID)
		return err
	})
	if err != nil {
		return Site{}, err
	}
	return out, nil
}

// explainUpdateMiss decides between "the site is gone" and "somebody else
// wrote first" after a guarded UPDATE matched no row.
func (r *Repo) explainUpdateMiss(ctx context.Context, q queryer, id string, expectedRV int) error {
	var current int
	err := q.QueryRowContext(ctx,
		`SELECT resource_version FROM sp_sites WHERE id = ?`, id).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("update site %s: %w", id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("update site %s: %w", id, err)
	}
	return fmt.Errorf("update site %s: expected resource version %d, current %d: %w",
		id, expectedRV, current, ErrVersionConflict)
}

// DeleteSiteTx removes the site row inside a transaction and nothing else.
//
// The version history is kept: "we deleted this site" must not also erase the
// configurations it served, and a restored or recreated site may need them for
// audit. The trash entry, certificate and backups are separate resources the
// caller retires explicitly. The web root is never touched — it was never the
// database's.
func (r *Repo) DeleteSiteTx(ctx context.Context, id string) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sp_sites WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete site %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("delete site %s: %w", id, err)
		}
		if n == 0 {
			return fmt.Errorf("delete site %s: %w", id, ErrNotFound)
		}
		return nil
	})
}

// getSite reads one site through a queryer (the pool or an open transaction).
func getSite(ctx context.Context, q queryer, id string) (Site, error) {
	row := q.QueryRowContext(ctx,
		`SELECT `+siteColumns+` FROM sp_sites WHERE id = ?`, id)
	s, err := scanSite(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, fmt.Errorf("site %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Site{}, fmt.Errorf("get site %s: %w", id, err)
	}
	return s, nil
}

// withSiteDefaults fills what a new or replaced row must not carry as zero.
func withSiteDefaults(s Site) Site {
	if s.Runtime == "" {
		s.Runtime = DefaultRuntime
	}
	if s.Listen <= 0 {
		s.Listen = DefaultListen
	}
	if s.Template == "" {
		s.Template = DefaultTemplate
	}
	if s.TemplateVersion <= 0 {
		s.TemplateVersion = DefaultTemplateVersion
	}
	if strings.TrimSpace(s.Category) == "" {
		s.Category = DefaultCategory
	}
	if s.Domains == nil {
		s.Domains = []string{}
	}
	return s
}

// scanSite maps one row in siteColumns order.
func scanSite(sc scanner) (Site, error) {
	var (
		s                     Site
		domains               string
		tls, forceHTTPS, hsts int
		created, updated      int64
	)
	if err := sc.Scan(&s.ID, &s.Name, &domains, &s.Root, &s.Runtime, &s.Listen,
		&s.Version, &s.ResourceVersion, &s.Template, &s.TemplateVersion,
		&tls, &forceHTTPS, &hsts, &s.PHPVersion, &s.Upstream, &s.Category,
		&created, &updated, &s.NodeID); err != nil {
		return Site{}, err
	}
	d, err := decodeDomains(domains)
	if err != nil {
		return Site{}, fmt.Errorf("site %s: %w", s.ID, err)
	}
	s.Domains = d
	s.TLS = tls != 0
	s.ForceHTTPS = forceHTTPS != 0
	s.HSTS = hsts != 0
	s.CreatedAt = millis(created)
	s.UpdatedAt = millis(updated)
	return s, nil
}
