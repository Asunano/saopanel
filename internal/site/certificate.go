package site

// Certificate metadata. The certificate bytes and the private key live on the
// node under CertDir; the panel stores only what it needs to answer status,
// expiry and renewal questions. The private key is deliberately absent from
// this type and from every JSON shape built from it.

import "time"

// CertificateStatus is the lifecycle state of a site's certificate.
type CertificateStatus string

const (
	CertificateAbsent  CertificateStatus = "absent"
	CertificatePending CertificateStatus = "pending"
	CertificateValid   CertificateStatus = "valid"
	CertificateExpired CertificateStatus = "expired"
	CertificateError   CertificateStatus = "error"
)

// Certificate is one site's certificate metadata.
type Certificate struct {
	SiteID            string            `json:"site_id"`
	PrimaryDomain     string            `json:"primary_domain"`
	Domains           []string          `json:"domains"`
	Status            CertificateStatus `json:"status"`
	NotBefore         time.Time         `json:"not_before,omitempty"`
	NotAfter          time.Time         `json:"not_after,omitempty"`
	Serial            string            `json:"serial,omitempty"`
	FingerprintSHA256 string            `json:"fingerprint_sha256,omitempty"`
	LastError         string            `json:"last_error,omitempty"`
	IssuedAt          time.Time         `json:"issued_at,omitempty"`
	RenewedAt         time.Time         `json:"renewed_at,omitempty"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// CertificateView is the API shape. It is the same data, named separately so
// an accidental future field on Certificate does not automatically leak into
// the browser.
type CertificateView struct {
	SiteID            string            `json:"site_id"`
	PrimaryDomain     string            `json:"primary_domain"`
	Domains           []string          `json:"domains"`
	Status            CertificateStatus `json:"status"`
	NotBefore         *time.Time        `json:"not_before,omitempty"`
	NotAfter          *time.Time        `json:"not_after,omitempty"`
	Serial            string            `json:"serial,omitempty"`
	FingerprintSHA256 string            `json:"fingerprint_sha256,omitempty"`
	LastError         string            `json:"last_error,omitempty"`
	IssuedAt          *time.Time        `json:"issued_at,omitempty"`
	RenewedAt         *time.Time        `json:"renewed_at,omitempty"`
	UpdatedAt         time.Time         `json:"updated_at"`
	// RenewInDays is negative once the certificate has expired.
	RenewInDays int `json:"renew_in_days"`
}

// View converts the metadata into the browser shape. Zero times become
// omitted, not year 1.
func (c Certificate) View(now time.Time) CertificateView {
	v := CertificateView{
		SiteID: c.SiteID, PrimaryDomain: c.PrimaryDomain, Domains: c.Domains,
		Status: c.Status, Serial: c.Serial, FingerprintSHA256: c.FingerprintSHA256,
		LastError: c.LastError, UpdatedAt: c.UpdatedAt,
	}
	if !c.NotBefore.IsZero() {
		t := c.NotBefore
		v.NotBefore = &t
	}
	if !c.NotAfter.IsZero() {
		t := c.NotAfter
		v.NotAfter = &t
		v.RenewInDays = int(t.Sub(now).Hours() / 24)
	}
	if !c.IssuedAt.IsZero() {
		t := c.IssuedAt
		v.IssuedAt = &t
	}
	if !c.RenewedAt.IsZero() {
		t := c.RenewedAt
		v.RenewedAt = &t
	}
	return v
}

// Expired reports whether the metadata says the certificate is past its
// validity. A zero NotAfter is not evidence of expiry; it is evidence that no
// certificate has been issued.
func (c Certificate) Expired(now time.Time) bool {
	return !c.NotAfter.IsZero() && !now.Before(c.NotAfter)
}

// DueForRenewal reports whether the certificate is inside the renewal
// window. Absent or failed certificates are not renewed automatically: the
// operator has to issue them first.
func (c Certificate) DueForRenewal(now time.Time, window time.Duration) bool {
	if c.NotAfter.IsZero() {
		return false
	}
	return !now.Add(window).Before(c.NotAfter)
}
