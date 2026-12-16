package siterepo

// sp_site_certificates: one certificate row per site, keyed by site id because
// a site has at most one live certificate. The certificate bytes and the
// private key live on the node under state/certs/; this table stores only what
// answers status, expiry and renewal questions, and the private key is absent
// from the type on purpose.
//
// There is no resource_version column (0004_site_certificates_backups.sql):
// updated_at is the only mutable fact and the ETag is derived from it. The
// repository therefore stamps UpdatedAt on every save instead of taking the
// caller's value, so a renewal always invalidates a cached read.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Certificate is one site's certificate metadata. A zero NotBefore/NotAfter
// means "no certificate has been issued yet", not year 1.
type Certificate struct {
	SiteID            string
	NodeID            string
	PrimaryDomain     string
	Domains           []string
	Status            string
	NotBefore         time.Time
	NotAfter          time.Time
	Serial            string
	FingerprintSHA256 string
	LastError         string
	IssuedAt          time.Time
	RenewedAt         time.Time
	UpdatedAt         time.Time
}

const certificateColumns = `site_id, node_id, primary_domain, domains, status,
	not_before, not_after, serial, fingerprint_sha256, last_error, issued_at,
	renewed_at, updated_at`

// GetCertificate returns one site's metadata or ErrNotFound.
func (r *Repo) GetCertificate(ctx context.Context, siteID string) (Certificate, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+certificateColumns+` FROM sp_site_certificates WHERE site_id = ?`, siteID)
	c, err := scanCertificate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Certificate{}, fmt.Errorf("certificate for %s: %w", siteID, ErrNotFound)
	}
	if err != nil {
		return Certificate{}, fmt.Errorf("get certificate for %s: %w", siteID, err)
	}
	return c, nil
}

// ListCertificates returns every certificate row, ordered by site id. The
// renewal loop asks this question across all sites.
func (r *Repo) ListCertificates(ctx context.Context) ([]Certificate, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+certificateColumns+` FROM sp_site_certificates ORDER BY site_id`)
	if err != nil {
		return nil, fmt.Errorf("list certificates: %w", err)
	}
	defer rows.Close()

	out := make([]Certificate, 0, 8)
	for rows.Next() {
		c, err := scanCertificate(rows)
		if err != nil {
			return nil, fmt.Errorf("list certificates: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list certificates: %w", err)
	}
	return out, nil
}

// SaveCertificate inserts or replaces one site's metadata.
//
// node_id is this repository's, UpdatedAt is stamped now (the ETag input), and
// the status is the caller's: the issue/renew/expire state machine lives in
// the certificate service, not here. The domains are stored as a JSON array.
func (r *Repo) SaveCertificate(ctx context.Context, c Certificate) error {
	if c.SiteID == "" {
		return errors.New("siterepo: save certificate: site id is required")
	}
	if c.Status == "" {
		return errors.New("siterepo: save certificate: status is required")
	}

	_, err := r.db.ExecContext(ctx, `INSERT INTO sp_site_certificates
			(site_id, node_id, primary_domain, domains, status, not_before,
			 not_after, serial, fingerprint_sha256, last_error, issued_at,
			 renewed_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id) DO UPDATE SET
			node_id = excluded.node_id,
			primary_domain = excluded.primary_domain,
			domains = excluded.domains,
			status = excluded.status,
			not_before = excluded.not_before,
			not_after = excluded.not_after,
			serial = excluded.serial,
			fingerprint_sha256 = excluded.fingerprint_sha256,
			last_error = excluded.last_error,
			issued_at = excluded.issued_at,
			renewed_at = excluded.renewed_at,
			updated_at = excluded.updated_at`,
		c.SiteID, r.nodeID, c.PrimaryDomain, encodeDomains(c.Domains), c.Status,
		optTime(c.NotBefore), optTime(c.NotAfter), nullText(c.Serial),
		nullText(c.FingerprintSHA256), nullText(c.LastError),
		optTime(c.IssuedAt), optTime(c.RenewedAt), r.nowMillis())
	if err != nil {
		return fmt.Errorf("save certificate for %s: %w", c.SiteID, classifyWrite(err))
	}
	return nil
}

// DeleteCertificate removes one site's metadata. It never touches the files
// under state/certs/: a site deleted into the trash may be restored.
func (r *Repo) DeleteCertificate(ctx context.Context, siteID string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM sp_site_certificates WHERE site_id = ?`, siteID)
	if err != nil {
		return fmt.Errorf("delete certificate for %s: %w", siteID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete certificate for %s: %w", siteID, err)
	}
	if n == 0 {
		return fmt.Errorf("delete certificate for %s: %w", siteID, ErrNotFound)
	}
	return nil
}

func scanCertificate(sc scanner) (Certificate, error) {
	var (
		c                            Certificate
		domains                      string
		notBefore, notAfter          sql.NullInt64
		issued, renewed              sql.NullInt64
		serial, fingerprint, lastErr sql.NullString
		updated                      int64
	)
	if err := sc.Scan(&c.SiteID, &c.NodeID, &c.PrimaryDomain, &domains,
		&c.Status, &notBefore, &notAfter, &serial, &fingerprint, &lastErr,
		&issued, &renewed, &updated); err != nil {
		return Certificate{}, err
	}
	d, err := decodeDomains(domains)
	if err != nil {
		return Certificate{}, fmt.Errorf("certificate for %s: %w", c.SiteID, err)
	}
	c.Domains = d
	c.Serial = serial.String
	c.FingerprintSHA256 = fingerprint.String
	c.LastError = lastErr.String
	c.NotBefore = timeOrZero(notBefore)
	c.NotAfter = timeOrZero(notAfter)
	c.IssuedAt = timeOrZero(issued)
	c.RenewedAt = timeOrZero(renewed)
	c.UpdatedAt = millis(updated)
	return c, nil
}

// timeOrZero is timeOrNil for a value field: an absent stamp is the zero time.
func timeOrZero(ms sql.NullInt64) time.Time {
	if !ms.Valid {
		return time.Time{}
	}
	return millis(ms.Int64)
}
