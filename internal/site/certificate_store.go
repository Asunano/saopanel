package site

// Certificate metadata persistence. It is a separate file from the site table
// because it is a separate resource: a certificate can be absent, failed or
// being renewed while the site row is perfectly valid.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"saopanel/internal/store/writer"
)

// ErrCertificateNotFound is returned when a site has no certificate row.
var ErrCertificateNotFound = errors.New("certificate not found")

// CertificateStore reads and writes sp_site_certificates.
type CertificateStore struct {
	db  *sql.DB
	w   *writer.Writer
	now func() time.Time
}

// NewCertificateStore builds the store.
func NewCertificateStore(db *sql.DB, w *writer.Writer, now func() time.Time) *CertificateStore {
	if now == nil {
		now = time.Now
	}
	return &CertificateStore{db: db, w: w, now: now}
}

// SaveCertificate inserts or updates one site's metadata.
func (s *CertificateStore) SaveCertificate(ctx context.Context, c Certificate) error {
	if c.SiteID == "" {
		return errors.New("certificate: site id is required")
	}
	if c.Status == "" {
		c.Status = CertificateAbsent
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = s.now().UTC()
	}
	return s.w.Exec(ctx, `INSERT INTO sp_site_certificates
			(site_id, primary_domain, domains, status, not_before, not_after,
			 serial, fingerprint_sha256, last_error, issued_at, renewed_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id) DO UPDATE SET
			primary_domain=excluded.primary_domain, domains=excluded.domains,
			status=excluded.status, not_before=excluded.not_before,
			not_after=excluded.not_after, serial=excluded.serial,
			fingerprint_sha256=excluded.fingerprint_sha256,
			last_error=excluded.last_error, issued_at=excluded.issued_at,
			renewed_at=excluded.renewed_at, updated_at=excluded.updated_at`,
		c.SiteID, c.PrimaryDomain, EncodeDomains(c.Domains), string(c.Status),
		unixOrZero(c.NotBefore), unixOrZero(c.NotAfter), c.Serial,
		c.FingerprintSHA256, c.LastError, unixOrZero(c.IssuedAt),
		unixOrZero(c.RenewedAt), c.UpdatedAt.UnixMilli())
}

// GetCertificate reads one site's metadata.
func (s *CertificateStore) GetCertificate(ctx context.Context, siteID string) (Certificate, error) {
	row := s.db.QueryRowContext(ctx, `SELECT site_id, primary_domain, domains,
		status, not_before, not_after, serial, fingerprint_sha256, last_error,
		issued_at, renewed_at, updated_at
		FROM sp_site_certificates WHERE site_id = ?`, siteID)
	c, err := scanCertificate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Certificate{}, ErrCertificateNotFound
	}
	return c, err
}

// ListCertificates returns every certificate row. The renewal loop uses it.
func (s *CertificateStore) ListCertificates(ctx context.Context) ([]Certificate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id, primary_domain, domains,
		status, not_before, not_after, serial, fingerprint_sha256, last_error,
		issued_at, renewed_at, updated_at
		FROM sp_site_certificates ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Certificate, 0, 8)
	for rows.Next() {
		c, err := scanCertificate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteCertificate removes one site's metadata. It never touches the
// certificate files: a site deleted into the trash may be restored.
func (s *CertificateStore) DeleteCertificate(ctx context.Context, siteID string) error {
	return s.w.Exec(ctx, `DELETE FROM sp_site_certificates WHERE site_id = ?`, siteID)
}

func scanCertificate(row interface{ Scan(...any) error }) (Certificate, error) {
	var c Certificate
	var domains, status string
	var notBefore, notAfter, issuedAt, renewedAt, updatedAt int64
	err := row.Scan(&c.SiteID, &c.PrimaryDomain, &domains, &status,
		&notBefore, &notAfter, &c.Serial, &c.FingerprintSHA256, &c.LastError,
		&issuedAt, &renewedAt, &updatedAt)
	if err != nil {
		return Certificate{}, err
	}
	d, err := DecodeDomains(domains)
	if err != nil {
		return Certificate{}, fmt.Errorf("certificate %s: domains: %w", c.SiteID, err)
	}
	c.Domains = d
	c.Status = CertificateStatus(status)
	c.NotBefore = timeFromUnixMilli(notBefore)
	c.NotAfter = timeFromUnixMilli(notAfter)
	c.IssuedAt = timeFromUnixMilli(issuedAt)
	c.RenewedAt = timeFromUnixMilli(renewedAt)
	c.UpdatedAt = timeFromUnixMilli(updatedAt)
	return c, nil
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func timeFromUnixMilli(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
