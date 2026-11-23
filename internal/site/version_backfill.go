package site

// The backfill: the sites that existed before the version table get one
// version each.
//
// This is the one piece of the version history that is not a transaction.
// It runs at start, over sites that are already serving, and it only ever
// adds what is missing: a site that already has a version keeps it.
//
// The rule it follows is "never lose what an operator can see". A site whose
// configuration cannot be read still gets a version, marked missing. The
// site list must not depend on a file being there.

import (
	"context"
	"fmt"
)

// BackfillSiteVersions gives the sites that existed before the version table
// one version each.
//
// The sites that predate the table have no history, and pretending they do
// would leave them with an empty version list forever. Each one gets a
// version 1 carrying what it is serving right now, read through the reader
// the caller supplies.
//
// A site whose configuration cannot be read gets a version marked missing
// instead of no version at all: the site still has to appear in the list,
// and "its file is gone" is a fact worth recording rather than a reason to
// skip it.
//
// The backfill never blocks the site list. A site it cannot read is recorded
// as missing and the walk continues.
func (s *Store) BackfillSiteVersions(ctx context.Context, read ConfReader) (int, error) {
	sites, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, site := range sites {
		have, err := s.hasVersion(ctx, site.ID)
		if err != nil {
			return count, err
		}
		if have {
			continue
		}
		if err := s.backfillOne(ctx, site, read); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// backfillOne writes the version 1 row of one site.
func (s *Store) backfillOne(ctx context.Context, site Site, read ConfReader) error {
	v := Version{
		SiteID:          site.ID,
		Version:         1,
		Status:          StatusCurrent,
		Template:        legacyTemplate(site),
		TemplateVersion: site.TemplateVersion,
		BaseVersion:     0,
		Actor:           "system",
		Tool:            "site.backfill",
		Note:            "backfilled from the running configuration",
		CreatedAt:       s.now().UTC(),
	}
	if v.TemplateVersion == 0 {
		v.TemplateVersion = 1
	}
	if read != nil {
		if conf, ok := read(site.ID); ok {
			v.Conf = conf
			v.SHA256 = SHA256Hex(conf)
		}
	}
	if v.Conf == "" {
		// The file is gone. The site still exists in the model, so it still
		// needs a version; recording it as missing is what lets the panel say
		// "this site's file is not there" instead of "this site has no
		// history".
		v.Status = StatusMissing
		v.Note = "no configuration file was found for this site"
		v.SHA256 = ""
	}
	err := s.w.Exec(ctx, `INSERT INTO sp_site_versions
			(site_id, version, status, template, template_version, conf, sha256,
			 base_version, actor, tool, approval_id, note, created_at, committed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.SiteID, v.Version, v.Status, v.Template, v.TemplateVersion, v.Conf, v.SHA256,
		v.BaseVersion, v.Actor, v.Tool, nullString(v.ApprovalID), nullString(v.Note),
		v.CreatedAt.UnixMilli(), v.CreatedAt.UnixMilli())
	if err != nil {
		return fmt.Errorf("backfill site %s: %w", site.ID, err)
	}
	return nil
}

// legacyTemplate repairs the S1/S2 migration default. 0015 added
// template='static' to every old row, including rows whose runtime is php or
// proxy; a backfilled version must name the template that actually wrote the
// bytes, not the column default.
func legacyTemplate(site Site) string {
	if site.Template == "" {
		if site.Runtime == "" {
			return TemplateStatic
		}
		return string(site.Runtime)
	}
	if site.Template == TemplateStatic && site.Runtime != RuntimeStatic && site.Runtime != "" {
		return string(site.Runtime)
	}
	return site.Template
}

// hasVersion reports whether a site already has any version row.
func (s *Store) hasVersion(ctx context.Context, siteID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_site_versions WHERE site_id = ?`, siteID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
