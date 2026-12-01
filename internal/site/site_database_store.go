package site

// The site/database association. The catalog rows are the proof that a server
// and database really exist; the binding table only records the relationship.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const siteDatabaseColumns = `b.site_id, b.database_id, b.purpose, b.created_at,
	d.server_id, d.name, d.charset, s.engine, s.listen, s.management_mode`

// ListSiteDatabases returns the databases bound to one site, with the server
// and database fields the page needs.
func (s *Store) ListSiteDatabases(ctx context.Context, siteID string) ([]SiteDatabase, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+siteDatabaseColumns+`
		FROM sp_site_databases b
		JOIN sp_databases d ON d.id = b.database_id
		JOIN sp_database_servers s ON s.id = d.server_id
		WHERE b.site_id = ? ORDER BY b.created_at, d.name`, siteID)
	if err != nil {
		return nil, fmt.Errorf("list site databases: %w", err)
	}
	defer rows.Close()
	out := make([]SiteDatabase, 0, 4)
	for rows.Next() {
		v, err := scanSiteDatabase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// BindSiteDatabase records a relationship after checking that the site, the
// server and the database all exist. Repeating the same pair updates its
// purpose and keeps the original created_at, so the operation is idempotent.
func (s *Store) BindSiteDatabase(ctx context.Context, siteID, serverID, databaseID, purpose string) (SiteDatabase, error) {
	if err := s.requireSite(ctx, siteID); err != nil {
		return SiteDatabase{}, err
	}
	if serverID == "" {
		return SiteDatabase{}, ErrDatabaseServerNotFound
	}
	if databaseID == "" {
		return SiteDatabase{}, ErrDatabaseNotFound
	}

	var engine, listen, mode string
	err := s.db.QueryRowContext(ctx,
		`SELECT engine, listen, management_mode FROM sp_database_servers WHERE id = ?`,
		serverID).Scan(&engine, &listen, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteDatabase{}, ErrDatabaseServerNotFound
	}
	if err != nil {
		return SiteDatabase{}, fmt.Errorf("read database server %s: %w", serverID, err)
	}

	var name, charset string
	err = s.db.QueryRowContext(ctx,
		`SELECT name, charset FROM sp_databases WHERE id = ? AND server_id = ?`,
		databaseID, serverID).Scan(&name, &charset)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteDatabase{}, ErrDatabaseNotFound
	}
	if err != nil {
		return SiteDatabase{}, fmt.Errorf("read database %s: %w", databaseID, err)
	}

	now := s.now().UTC().UnixMilli()
	if err := s.w.Exec(ctx, `INSERT INTO sp_site_databases
			(site_id, database_id, purpose, created_at)
		VALUES (?,?,?,?)
		ON CONFLICT(site_id, database_id) DO UPDATE SET
			purpose = excluded.purpose`, siteID, databaseID, purpose, now); err != nil {
		return SiteDatabase{}, fmt.Errorf("bind database %s to site %s: %w", databaseID, siteID, err)
	}
	return s.getSiteDatabase(ctx, siteID, databaseID)
}

// UnbindSiteDatabase removes the relationship. The database and its data are
// untouched.
func (s *Store) UnbindSiteDatabase(ctx context.Context, siteID, databaseID string) error {
	if err := s.requireSite(ctx, siteID); err != nil {
		return err
	}
	n, err := s.w.ExecResult(ctx,
		`DELETE FROM sp_site_databases WHERE site_id = ? AND database_id = ?`,
		siteID, databaseID)
	if err != nil {
		return fmt.Errorf("unbind database %s from site %s: %w", databaseID, siteID, err)
	}
	if n == 0 {
		return ErrSiteDatabaseNotFound
	}
	return nil
}

func (s *Store) getSiteDatabase(ctx context.Context, siteID, databaseID string) (SiteDatabase, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+siteDatabaseColumns+`
		FROM sp_site_databases b
		JOIN sp_databases d ON d.id = b.database_id
		JOIN sp_database_servers s ON s.id = d.server_id
		WHERE b.site_id = ? AND b.database_id = ?`, siteID, databaseID)
	v, err := scanSiteDatabase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteDatabase{}, ErrSiteDatabaseNotFound
	}
	return v, err
}

func (s *Store) requireSite(ctx context.Context, siteID string) error {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_sites WHERE id = ?`, siteID).Scan(&n); err != nil {
		return fmt.Errorf("read site %s: %w", siteID, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanSiteDatabase(row interface{ Scan(...any) error }) (SiteDatabase, error) {
	var v SiteDatabase
	var created int64
	if err := row.Scan(&v.SiteID, &v.DatabaseID, &v.Purpose, &created,
		&v.ServerID, &v.DatabaseName, &v.Charset, &v.Engine, &v.ServerListen,
		&v.ManagementMode); err != nil {
		return SiteDatabase{}, err
	}
	v.CreatedAt = timeFromMilli(created)
	return v, nil
}

// timeFromMilli keeps the timestamp conversion in one place; the column stores
// Unix milliseconds exactly as the rest of the panel does.
func timeFromMilli(ms int64) time.Time {
	return time.UnixMilli(ms).UTC()
}
