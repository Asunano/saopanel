package siterepo

// sp_site_databases: which databases a site uses (migrations/node/0010_site_databases.sql).
//
// A binding is a link, not ownership. The node schema has no foreign keys on
// purpose (agent-data-ownership §3.3), so this repository owns the one rule the
// schema cannot express here: a binding is only written for a site row that
// exists. Database existence is the caller's optional validator — databaserepo
// owns that table and the API resolves the row first — and this file never
// imports it, so the two stores stay independent.
//
// There is no resource_version and no update path: a binding is created or
// removed, and the parent site's If-Match is the concurrency guard
// (agent-data-ownership §2.8). node_id is repository-owned: the caller cannot
// bind a site on another node, and the value is never read from the request.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SiteDatabase is one sp_site_databases row.
//
// ServerID is a copy of sp_databases.server_id taken at bind time: it keeps the
// answer available to a reader that no longer resolves the database row, but
// the database row remains the authority.
type SiteDatabase struct {
	SiteID     string
	DatabaseID string
	NodeID     string
	ServerID   string
	Purpose    string
	CreatedAt  time.Time
}

// siteDatabaseColumns is the SELECT list of one binding. scanSiteDatabase must
// match it.
const siteDatabaseColumns = `site_id, database_id, node_id, server_id, purpose, created_at`

// scanSiteDatabase maps one row in siteDatabaseColumns order.
func scanSiteDatabase(sc scanner) (SiteDatabase, error) {
	var (
		binding SiteDatabase
		created int64
	)
	if err := sc.Scan(&binding.SiteID, &binding.DatabaseID, &binding.NodeID,
		&binding.ServerID, &binding.Purpose, &created); err != nil {
		return SiteDatabase{}, err
	}
	binding.CreatedAt = millis(created)
	return binding, nil
}

// GetSiteDatabase returns one binding or wraps ErrNotFound. The composite key
// is the lookup, so a database id from another site is not a cross-site read.
func (r *Repo) GetSiteDatabase(ctx context.Context, siteID, databaseID string) (SiteDatabase, error) {
	siteID, databaseID = strings.TrimSpace(siteID), strings.TrimSpace(databaseID)
	if siteID == "" || databaseID == "" {
		return SiteDatabase{}, errors.New("siterepo: get site database: site id and database id are required")
	}
	row := r.db.QueryRowContext(ctx,
		`SELECT `+siteDatabaseColumns+` FROM sp_site_databases
		  WHERE site_id = ? AND database_id = ?`, siteID, databaseID)
	binding, err := scanSiteDatabase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteDatabase{}, fmt.Errorf("site database %s/%s: %w", siteID, databaseID, ErrNotFound)
	}
	if err != nil {
		return SiteDatabase{}, fmt.Errorf("get site database %s/%s: %w", siteID, databaseID, err)
	}
	return binding, nil
}

// ListSiteDatabases returns one site's bindings ordered by database id, which is
// the stable order a list response and a dump loop both read. The result is
// never nil, so an unbound site encodes as [] rather than null.
//
// The parent site's existence is the caller's gate: the API answers 404 before
// it asks for the list, and this read deliberately stays a plain child query.
func (r *Repo) ListSiteDatabases(ctx context.Context, siteID string) ([]SiteDatabase, error) {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return nil, errors.New("siterepo: list site databases: site id is required")
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+siteDatabaseColumns+` FROM sp_site_databases
		  WHERE site_id = ? ORDER BY database_id`, siteID)
	if err != nil {
		return nil, fmt.Errorf("list site databases of %s: %w", siteID, err)
	}
	defer rows.Close()

	out := make([]SiteDatabase, 0, 8)
	for rows.Next() {
		binding, err := scanSiteDatabase(rows)
		if err != nil {
			return nil, fmt.Errorf("list site databases of %s: %w", siteID, err)
		}
		out = append(out, binding)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list site databases of %s: %w", siteID, err)
	}
	return out, nil
}

// BindSiteDatabase links one database to one site.
//
// The site row must exist and the check runs in the same transaction as the
// insert: a site deleted between an existence check and the write cannot leave
// a binding for a site that is gone. The database row is not read here — the
// caller's optional validator (the API resolves it through databaserepo) owns
// that, and a schema without foreign keys cannot be made to enforce it.
//
// node_id and created_at are repository-owned. A repeated bind is ErrExists, not
// an upsert: the purpose of an existing binding is the caller's to read and
// decide on, not a value this create may silently overwrite.
func (r *Repo) BindSiteDatabase(ctx context.Context, siteID, databaseID, serverID, purpose string) error {
	siteID, databaseID = strings.TrimSpace(siteID), strings.TrimSpace(databaseID)
	serverID, purpose = strings.TrimSpace(serverID), strings.TrimSpace(purpose)
	switch {
	case siteID == "":
		return errors.New("siterepo: bind site database: site id is required")
	case databaseID == "":
		return errors.New("siterepo: bind site database: database id is required")
	case serverID == "":
		return errors.New("siterepo: bind site database: server id is required")
	}
	now := r.nowMillis()
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := requireSiteRow(ctx, tx, siteID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sp_site_databases
				(site_id, database_id, node_id, server_id, purpose, created_at)
			VALUES (?,?,?,?,?,?)`,
			siteID, databaseID, r.nodeID, serverID, purpose, now)
		if err != nil {
			return fmt.Errorf("bind database %s to site %s: %w",
				databaseID, siteID, classifyWrite(err))
		}
		return nil
	})
}

// UnbindSiteDatabase removes one binding. A row that is not there is
// ErrNotFound, so a repeated DELETE answers 404 instead of a silent success.
func (r *Repo) UnbindSiteDatabase(ctx context.Context, siteID, databaseID string) error {
	siteID, databaseID = strings.TrimSpace(siteID), strings.TrimSpace(databaseID)
	switch {
	case siteID == "":
		return errors.New("siterepo: unbind site database: site id is required")
	case databaseID == "":
		return errors.New("siterepo: unbind site database: database id is required")
	}
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM sp_site_databases WHERE site_id = ? AND database_id = ?`,
		siteID, databaseID)
	if err != nil {
		return fmt.Errorf("unbind database %s from site %s: %w", databaseID, siteID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("unbind database %s from site %s: %w", databaseID, siteID, err)
	}
	if n == 0 {
		return fmt.Errorf("unbind database %s from site %s: %w", databaseID, siteID, ErrNotFound)
	}
	return nil
}

// RemoveAllForSite removes every binding of one site. It is the delete path's
// cleanup and is idempotent: a site with no bindings is not an error, because a
// repeated delete must not fail on the second pass.
//
// The site row itself is not removed here. A delete that must retire both uses
// DeleteSiteWithBindingsTx: two statements in two transactions would leave a
// window in which the row is gone and its links are not.
func (r *Repo) RemoveAllForSite(ctx context.Context, siteID string) error {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return errors.New("siterepo: remove site databases: site id is required")
	}
	return removeSiteDatabases(ctx, r.db, siteID)
}

// DeleteSiteWithBindingsTx removes a site row and every database binding of it
// in one transaction. It is DeleteSiteTx plus the cleanup this table owes the
// delete path: the node schema has no foreign key (agent-data-ownership §3.3),
// so nothing else retires a link to a site that no longer exists.
//
// One transaction, both statements. The row goes first, so the second pass is
// the same ErrNotFound DeleteSiteTx returns and the rollback leaves the table
// as it was; a binding delete the store refuses rolls the row back with it, so
// a site that still exists keeps its links. The rest of the delete path's
// stores — versions, trash, certificates, backups — are not touched: this
// method owns the row and its children, nothing else.
func (r *Repo) DeleteSiteWithBindingsTx(ctx context.Context, id string) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := deleteSiteRowTx(ctx, tx, id); err != nil {
			return err
		}
		return removeSiteDatabases(ctx, tx, id)
	})
}

// deleteSiteRowTx removes one sp_sites row through the caller's transaction.
// sites.go owns the table and DeleteSiteTx is its one-shot delete; this copy
// exists because a delete that also retires the row's bindings must run both
// statements in one transaction, and a transaction cannot be nested.
func deleteSiteRowTx(ctx context.Context, tx *sql.Tx, id string) error {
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
}

// removeSiteDatabases deletes every binding of one site through one handle: the
// pool for a one-shot cleanup, a transaction when the removal must be atomic
// with the row that owns the links.
func removeSiteDatabases(ctx context.Context, q queryer, siteID string) error {
	if _, err := q.ExecContext(ctx,
		`DELETE FROM sp_site_databases WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("remove site databases of %s: %w", siteID, err)
	}
	return nil
}

// requireSiteRow proves the parent site exists inside the caller's transaction.
// It is the one check the schema cannot enforce (no foreign key), so it is a
// typed ErrNotFound rather than a driver error.
func requireSiteRow(ctx context.Context, q queryer, siteID string) error {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM sp_sites WHERE id = ?`, siteID).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("site %s: %w", siteID, ErrNotFound)
	case err != nil:
		return fmt.Errorf("get site %s: %w", siteID, err)
	default:
		return nil
	}
}
