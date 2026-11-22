package site

// Certificate lifecycle in the panel. The agent owns the files and the ACME
// protocol; this file owns the policy: the ACME email is required, the site
// must be HTTP-only before the first issue, a renewal never creates a new
// configuration version, and every write is audited.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	sitemodel "saopanel/internal/site"
)

const (
	CodeCertificateNotFound = "certificate_not_found"
	CodeACMEEmailRequired   = "acme_email_required"
	CodeTLSRequired         = "tls_required"
)

// certAgentRequest mirrors agentcore.SiteCertRequest without making the
// module depend on the agent package.
type certAgentRequest struct {
	SiteID    string   `json:"site_id"`
	Domains   []string `json:"domains"`
	Email     string   `json:"email"`
	Directory string   `json:"directory,omitempty"`
}

type certAgentResult struct {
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

// Certificate returns the site's certificate status. A site without a
// certificate row is not an error: it is the normal state before issue.
func (m *Module) Certificate(ctx context.Context, siteID string) (sitemodel.CertificateView, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	site, err := st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.CertificateView{}, versionError(err)
	}
	now := time.Now().UTC()
	cs, err := m.certificates()
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	c, err := cs.GetCertificate(ctx, siteID)
	if errors.Is(err, sitemodel.ErrCertificateNotFound) {
		return sitemodel.Certificate{
			SiteID: siteID, PrimaryDomain: primaryDomain(site), Domains: site.Domains,
			Status: sitemodel.CertificateAbsent, UpdatedAt: now,
		}.View(now), nil
	}
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	if c.Status == sitemodel.CertificateValid && c.Expired(now) {
		c.Status = sitemodel.CertificateExpired
	}
	return c.View(now), nil
}

// IssueCertificate obtains the first certificate. The site is rendered
// HTTP-only first, because the challenge must be reachable before a
// certificate exists; only after the agent installed the certificate does the
// site get its TLS block.
func (m *Module) IssueCertificate(ctx context.Context, siteID, actor, tool string) (sitemodel.CertificateView, error) {
	if strings.TrimSpace(m.deps.AcmeEmail) == "" {
		return sitemodel.CertificateView{}, coded(CodeACMEEmailRequired,
			"security.acme.email is required before issuing a certificate")
	}
	st, cs, err := m.certStores()
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		return sitemodel.CertificateView{}, coded(CodeSiteBusy,
			fmt.Sprintf("another change to site %s is in progress", siteID))
	}
	defer lock.unlock()

	site, err := m.prepareHTTPOnly(ctx, st, siteID, actor, tool)
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	return m.issueLocked(ctx, cs, site, actor, tool)
}

func (m *Module) certStores() (Store, CertificateStore, error) {
	st, err := m.store()
	if err != nil {
		return nil, nil, err
	}
	cs, err := m.certificates()
	if err != nil {
		return nil, nil, err
	}
	return st, cs, nil
}

// prepareHTTPOnly makes sure the v2 HTTP block with the challenge location is
// the current configuration before ACME is asked. A v1 site cannot serve the
// challenge path and a TLS block would point at files that do not exist yet.
func (m *Module) prepareHTTPOnly(ctx context.Context, st Store, siteID, actor, tool string) (sitemodel.Site, error) {
	site, err := st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.Site{}, versionError(err)
	}
	if err := validateCertDomains(site.Domains); err != nil {
		return sitemodel.Site{}, err
	}
	if site.TemplateVersion >= 2 {
		return site, nil
	}
	site.TemplateVersion = 2
	site.TLS = false
	site.ForceHTTPS = false
	site.HSTS = false
	if _, err := m.changeLocked(ctx, ChangeInput{Site: site, Actor: actor, Tool: tool,
		ApprovalID: approval.IDFrom(ctx), Note: "HTTP-only before certificate issue"}); err != nil {
		return sitemodel.Site{}, err
	}
	site, err = st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.Site{}, versionError(err)
	}
	return site, nil
}

func (m *Module) issueLocked(ctx context.Context, cs CertificateStore, site sitemodel.Site, actor, tool string) (sitemodel.CertificateView, error) {
	res, err := m.callAgentCert(ctx, "site.certIssue", certAgentRequest{
		SiteID: site.ID, Domains: site.Domains, Email: m.deps.AcmeEmail,
		Directory: m.deps.AcmeDirectory,
	})
	now := time.Now().UTC()
	if err != nil {
		m.recordCertFailure(ctx, cs, site, err, now)
		m.auditCert(ctx, "site.cert.issue.failed", actor, tool, site.ID, err)
		view, _ := m.Certificate(ctx, site.ID)
		return view, err
	}
	cert := certFromAgent(site, res, now)
	if old, err := cs.GetCertificate(ctx, site.ID); err == nil && !old.IssuedAt.IsZero() {
		cert.IssuedAt = old.IssuedAt
	}
	if err := cs.SaveCertificate(ctx, cert); err != nil {
		return sitemodel.CertificateView{}, err
	}
	if !site.TLS {
		site.TLS = true
		site.TemplateVersion = 2
		site.ForceHTTPS = false
		site.HSTS = false
		if _, err := m.changeLocked(ctx, ChangeInput{Site: site, Actor: actor, Tool: tool,
			ApprovalID: approval.IDFrom(ctx), Note: "certificate issued"}); err != nil {
			m.auditCert(ctx, "site.cert.issue.apply_failed", actor, tool, site.ID, err)
			return m.Certificate(ctx, site.ID)
		}
	}
	m.auditCert(ctx, "site.cert.issued", actor, tool, site.ID, nil)
	return m.Certificate(ctx, site.ID)
}

// RenewCertificate replaces the certificate at the same paths. It deliberately
// does not call Change: the configuration bytes did not change, so no version
// is allocated. The agent reloads nginx after a successful replacement.
func (m *Module) RenewCertificate(ctx context.Context, siteID, actor, tool string) (sitemodel.CertificateView, error) {
	if strings.TrimSpace(m.deps.AcmeEmail) == "" {
		return sitemodel.CertificateView{}, coded(CodeACMEEmailRequired,
			"security.acme.email is required before renewing a certificate")
	}
	st, cs, err := m.certStores()
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		return sitemodel.CertificateView{}, coded(CodeSiteBusy,
			fmt.Sprintf("another change to site %s is in progress", siteID))
	}
	defer lock.unlock()

	site, old, err := m.renewableSite(ctx, st, cs, siteID)
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	return m.renewLocked(ctx, cs, site, old, actor, tool)
}

func (m *Module) renewableSite(ctx context.Context, st Store, cs CertificateStore, siteID string) (sitemodel.Site, sitemodel.Certificate, error) {
	site, err := st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.Site{}, sitemodel.Certificate{}, versionError(err)
	}
	if err := validateCertDomains(site.Domains); err != nil {
		return sitemodel.Site{}, sitemodel.Certificate{}, err
	}
	if !site.TLS {
		return sitemodel.Site{}, sitemodel.Certificate{}, coded(CodeTLSRequired,
			"the site has no TLS configuration to renew")
	}
	old, err := cs.GetCertificate(ctx, siteID)
	if errors.Is(err, sitemodel.ErrCertificateNotFound) {
		return sitemodel.Site{}, sitemodel.Certificate{}, coded(CodeCertificateNotFound,
			"there is no certificate to renew; issue one first")
	}
	if err != nil {
		return sitemodel.Site{}, sitemodel.Certificate{}, err
	}
	if old.NotAfter.IsZero() {
		return sitemodel.Site{}, sitemodel.Certificate{}, coded(CodeCertificateNotFound,
			"there is no certificate to renew; issue one first")
	}
	return site, old, nil
}

func (m *Module) renewLocked(ctx context.Context, cs CertificateStore, site sitemodel.Site, old sitemodel.Certificate, actor, tool string) (sitemodel.CertificateView, error) {
	res, err := m.callAgentCert(ctx, "site.certRenew", certAgentRequest{
		SiteID: site.ID, Domains: site.Domains, Email: m.deps.AcmeEmail,
		Directory: m.deps.AcmeDirectory,
	})
	now := time.Now().UTC()
	if err != nil {
		old.Status = sitemodel.CertificateError
		old.LastError = err.Error()
		old.UpdatedAt = now
		if saveErr := cs.SaveCertificate(ctx, old); saveErr != nil {
			m.log().Error("site.cert.save_failure", "id", site.ID, "err", saveErr)
		}
		m.auditCert(ctx, "site.cert.renew.failed", actor, tool, site.ID, err)
		view, _ := m.Certificate(ctx, site.ID)
		return view, err
	}
	old.PrimaryDomain = primaryDomain(site)
	old.Domains = site.Domains
	old.Status = sitemodel.CertificateValid
	old.NotBefore = res.NotBefore
	old.NotAfter = res.NotAfter
	old.Serial = res.Serial
	old.FingerprintSHA256 = res.FingerprintSHA256
	old.LastError = ""
	old.RenewedAt = now
	old.UpdatedAt = now
	if err := cs.SaveCertificate(ctx, old); err != nil {
		return sitemodel.CertificateView{}, err
	}
	m.auditCert(ctx, "site.cert.renewed", actor, tool, site.ID, nil)
	return m.Certificate(ctx, site.ID)
}

// UpdateCertificateSettings changes the redirect/HSTS switches. It goes
// through the normal change path because both switches change the rendered
// configuration and therefore belong in the version history.
func (m *Module) UpdateCertificateSettings(ctx context.Context, siteID string, forceHTTPS, hsts bool, actor, tool string) (sitemodel.CertificateView, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.CertificateView{}, err
	}
	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		return sitemodel.CertificateView{}, coded(CodeSiteBusy,
			fmt.Sprintf("another change to site %s is in progress", siteID))
	}
	defer lock.unlock()
	site, err := st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.CertificateView{}, versionError(err)
	}
	if !site.TLS {
		return sitemodel.CertificateView{}, coded(CodeTLSRequired,
			"force HTTPS and HSTS need a certificate first")
	}
	site.ForceHTTPS = forceHTTPS
	site.HSTS = hsts
	if _, err := m.changeLocked(ctx, ChangeInput{Site: site, Actor: actor, Tool: tool,
		ApprovalID: approval.IDFrom(ctx), Note: "certificate settings"}); err != nil {
		return sitemodel.CertificateView{}, err
	}
	m.auditCert(ctx, "site.cert.settings", actor, tool, siteID, nil)
	return m.Certificate(ctx, siteID)
}

func (m *Module) certificates() (CertificateStore, error) {
	if m.deps.Certificates == nil {
		return nil, coded(CodeNoStore, "this panel has no certificate store")
	}
	return m.deps.Certificates, nil
}

func (m *Module) callAgentCert(ctx context.Context, tool string, req certAgentRequest) (certAgentResult, error) {
	c, err := m.caller()
	if err != nil {
		return certAgentResult{}, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return certAgentResult{}, err
	}
	_, data, err := c.Call(ctx, tool, raw)
	if err != nil {
		return certAgentResult{}, linkError(tool, err)
	}
	var res certAgentResult
	if err := json.Unmarshal(data, &res); err != nil {
		return certAgentResult{}, fmt.Errorf("%s: decode answer: %w", tool, err)
	}
	if !res.OK {
		return certAgentResult{}, coded(res.Code, res.Msg)
	}
	return res, nil
}

func certFromAgent(site sitemodel.Site, res certAgentResult, now time.Time) sitemodel.Certificate {
	c := sitemodel.Certificate{
		SiteID: site.ID, PrimaryDomain: primaryDomain(site), Domains: site.Domains,
		Status: sitemodel.CertificateValid, NotBefore: res.NotBefore,
		NotAfter: res.NotAfter, Serial: res.Serial,
		FingerprintSHA256: res.FingerprintSHA256, IssuedAt: now, UpdatedAt: now,
	}
	return c
}

func (m *Module) recordCertFailure(ctx context.Context, cs CertificateStore, site sitemodel.Site, cause error, now time.Time) {
	c, err := cs.GetCertificate(ctx, site.ID)
	if errors.Is(err, sitemodel.ErrCertificateNotFound) {
		c = sitemodel.Certificate{SiteID: site.ID, PrimaryDomain: primaryDomain(site), Domains: site.Domains}
	}
	c.Status = sitemodel.CertificateError
	c.LastError = cause.Error()
	c.UpdatedAt = now
	if saveErr := cs.SaveCertificate(ctx, c); saveErr != nil {
		m.log().Error("site.cert.save_failure", "id", site.ID, "err", saveErr)
	}
}

func (m *Module) auditCert(ctx context.Context, event, actor, tool, siteID string, cause error) {
	extra := map[string]any{"id": siteID}
	if cause != nil {
		extra["err"] = cause.Error()
	}
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Actor: actor, Tool: tool,
		ApprovalID: approval.IDFrom(ctx), Extra: extra,
	})
}

func primaryDomain(site sitemodel.Site) string {
	if len(site.Domains) == 0 {
		return ""
	}
	return site.Domains[0]
}

func validateCertDomains(domains []string) error {
	for _, d := range domains {
		if net.ParseIP(d) != nil {
			return coded("tls_domain_required",
				fmt.Sprintf("%s is an IP address; ACME certificates need a DNS name", d))
		}
	}
	return nil
}
