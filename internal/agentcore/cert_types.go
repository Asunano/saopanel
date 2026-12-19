package agentcore

// The certificate wire shapes. The request contains public inputs only: the
// panel never sends a private key, and the agent never returns one.

import "time"

// SiteCertRequest asks the agent to obtain or renew a certificate for a site.
// Site.ssl.issue and Site.ssl.renew use the same shape.
type SiteCertRequest struct {
	SiteID    string   `json:"site_id"`
	Domains   []string `json:"domains"`
	Email     string   `json:"email"`
	Directory string   `json:"directory,omitempty"`
	// Profile is the ACME certificate profile. Let's Encrypt requires the
	// short-lived "shortlived" profile for IP identifiers (about 160 hours),
	// while DNS names keep the CA default profile.
	Profile string `json:"profile,omitempty"`
}

// SiteCertResult is the public metadata of the certificate that is on disk.
// CertPath and KeyPath are paths, not contents; the key is never serialized.
type SiteCertResult struct {
	OK                bool      `json:"ok"`
	Code              string    `json:"code,omitempty"`
	Msg               string    `json:"msg,omitempty"`
	PrimaryDomain     string    `json:"primary_domain,omitempty"`
	Domains           []string  `json:"domains,omitempty"`
	CertPath          string    `json:"cert_path,omitempty"`
	KeyPath           string    `json:"key_path,omitempty"`
	NotBefore         time.Time `json:"not_before,omitempty"`
	NotAfter          time.Time `json:"not_after,omitempty"`
	Serial            string    `json:"serial,omitempty"`
	FingerprintSHA256 string    `json:"fingerprint_sha256,omitempty"`
}

// SiteReloadResult is the answer to site.reload. It exists for certificate
// renewal: the bytes on disk changed, the configuration did not, so no new
// version may be written.
type SiteReloadResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Output string `json:"output,omitempty"`
}
