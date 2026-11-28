package site

// The two aggregates the list page shows beside each row: how many backups the
// catalog holds, and when the certificate stops being valid.
//
// Neither belongs on sitemodel.Site. The site is a rendering model - what a
// file needs - and a backup table it never renders is not part of that. They
// are a read-side annotation of the list, exactly like the nginx state: the
// page is still a page when they cannot be answered.
//
// Both answers are one grouped query for the whole page, not one per row: the
// list is opened to look at every site, and a panel with forty sites would
// otherwise issue eighty queries to paint two columns.

import (
	"context"
	"database/sql"
	"strings"

	sitemodel "saopanel/internal/site"
)

// Queryer is the read-only half of the database handle.
//
// It is an interface rather than *sql.DB because module.go imports net/http
// and the architecture lint refuses both imports in one file. This method is
// the only one the two queries use.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// SiteExtra is what the list adds to one row. It is keyed by site id in
// ListResult.Extras, so a site that is not there has no known answer.
type SiteExtra struct {
	// BackupCount is how many backups the catalog still holds for the site.
	// Soft-deleted rows are audit records, not backups, so they are not
	// counted; see backupCounts.
	BackupCount int `json:"backup_count"`
	// CertNotAfter is the certificate's expiry in unix seconds; 0 means the
	// site has no certificate. The column stores milliseconds (the store
	// writes UnixMilli) and the conversion happens here, so the browser is
	// handed one unit and does not have to guess which.
	CertNotAfter int64 `json:"cert_not_after,omitempty"`
}

// extras answers both questions for the whole page: one query per column.
//
// A missing table is not an error: a database that predates migration 0016 or
// 0018 has no certificates and no backups, which is precisely what the empty
// answer says. A panel built without a database at all answers nothing, so the
// UI says "unknown" instead of claiming zero.
func (m *Module) extras(ctx context.Context, ids []string) (map[string]SiteExtra, error) {
	if m.deps.DB == nil {
		return nil, nil
	}
	if len(ids) == 0 {
		return map[string]SiteExtra{}, nil
	}
	backups, err := m.backupCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	notAfter, err := m.certNotAfter(ctx, ids)
	if err != nil {
		return nil, err
	}
	// Either query answers nil when its table does not exist yet, which is an
	// old database: the two columns are not there at all, so the answer is an
	// empty map rather than a zero written for every site.
	if backups == nil || notAfter == nil {
		return map[string]SiteExtra{}, nil
	}
	out := make(map[string]SiteExtra, len(ids))
	for _, id := range ids {
		out[id] = SiteExtra{BackupCount: backups[id], CertNotAfter: notAfter[id]}
	}
	return out, nil
}

// backupCounts is the backup column, in one query.
//
// Soft-deleted rows are excluded for the same reason the model's own
// ListBackups excludes them (internal/site/backup.go): the row survives as an
// audit record, but the archive is gone, and the list must not claim a backup
// the detail page will not show. Failed attempts still count - the row is
// there, and hiding it would make the column disagree with the catalog.
func (m *Module) backupCounts(ctx context.Context, ids []string) (map[string]int, error) {
	args := append(anyAll(ids), sitemodel.BackupDeleted)
	rows, err := m.deps.DB.QueryContext(ctx, `SELECT site_id, COUNT(1)
		FROM sp_site_backups WHERE site_id IN (`+placeholders(len(ids))+`)
		AND state != ? GROUP BY site_id`, args...)
	if isMissingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int, len(ids))
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// certNotAfter is the certificate column, in one query, in unix seconds.
//
// MAX is the answer to "when does this site's TLS stop working", and it is the
// only aggregate that stays right if a site ever holds more than one row.
func (m *Module) certNotAfter(ctx context.Context, ids []string) (map[string]int64, error) {
	rows, err := m.deps.DB.QueryContext(ctx, `SELECT site_id, MAX(not_after)
		FROM sp_site_certificates WHERE site_id IN (`+placeholders(len(ids))+`)
		GROUP BY site_id`, anyAll(ids)...)
	if isMissingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64, len(ids))
	for rows.Next() {
		var id string
		var ms sql.NullInt64
		if err := rows.Scan(&id, &ms); err != nil {
			return nil, err
		}
		// A NULL or zero value means no expiry was ever recorded, which the
		// page shows as "no certificate" rather than as 1970.
		if ms.Int64 > 0 {
			out[id] = ms.Int64 / 1000
		}
	}
	return out, rows.Err()
}

// placeholders builds "?,?,?" for an IN list.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// anyAll widens the ids for QueryContext's variadic arguments.
func anyAll(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// isMissingTable turns "this panel predates the table" into the empty answer.
// A query that failed for any other reason is still a failure: silence there
// would show zero backups for a site that has ten.
func isMissingTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}

// siteIDs is the key set the list asks about.
func siteIDs(rows []sitemodel.Site) []string {
	out := make([]string, 0, len(rows))
	for _, v := range rows {
		out = append(out, v.ID)
	}
	return out
}
