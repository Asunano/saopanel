package agentcore

// Automatic certificate renewal. Normal DNS certificates renew inside a 30-day
// window; Let's Encrypt IP certificates use the short-lived profile (about 160
// hours), so they renew inside a 48-hour window and therefore refresh roughly
// every five days, well inside the seven-day lifetime the operator sees.
//
// The loop is deliberately in the agent: it owns the certificate files, nginx
// reload and the certificate row. It skips a site whose update lock is busy and
// keeps the previous certificate row when ACME fails; the next pass retries
// after a short backoff recorded through UpdatedAt/LastError.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/siterepo"
)

const (
	// CertificateRenewEvery is how often the agent asks whether a certificate
	// is due. Hourly is cheap (one small table scan) and keeps short-lived IP
	// certificates well inside their 160-hour validity.
	CertificateRenewEvery = time.Hour

	certRenewWindowDNS     = 30 * 24 * time.Hour
	certRenewWindowShort   = 48 * time.Hour
	certShortLifetime      = 14 * 24 * time.Hour
	certRenewRetryBackoff  = 6 * time.Hour
	certRenewAuditEvent    = "site.certificate.renew"
	certRenewFallbackError = "automatic certificate renewal failed"
)

// certificateNeedsRenewal reports whether c is inside its renewal window. The
// second result says whether it is a short-lived certificate (any IP SAN or a
// lifetime of at most 14 days), which sets the tighter 48-hour window.
func certificateNeedsRenewal(c siterepo.Certificate, now time.Time) (bool, bool) {
	if c.NotAfter.IsZero() {
		return false, false
	}
	shortLived := certificateHasIP(c.Domains) ||
		(!c.NotBefore.IsZero() && c.NotAfter.Sub(c.NotBefore) <= certShortLifetime)
	if c.Status == "pending" {
		return false, shortLived
	}
	// A failed renewal is retried with backoff, not on every hourly pass. A
	// successful manual renewal clears LastError, so it also clears this gate.
	if c.LastError != "" && !c.UpdatedAt.IsZero() && now.Sub(c.UpdatedAt) < certRenewRetryBackoff {
		return false, shortLived
	}
	window := certRenewWindowDNS
	if shortLived {
		window = certRenewWindowShort
	}
	return !now.Add(window).Before(c.NotAfter), shortLived
}

func certificateHasIP(domains []string) bool {
	for _, d := range domains {
		d = strings.TrimSpace(strings.Trim(d, "[]"))
		if net.ParseIP(d) != nil {
			return true
		}
	}
	return false
}

// RenewDueCertificates renews every valid certificate inside its renewal window.
// It returns how many renewals succeeded; individual failures are logged and
// recorded on the certificate row without hiding the certificate that is still
// serving. A missing issuer/database is a no-op, matching the agent build
// without the site surface.
func (s *APIServer) RenewDueCertificates(ctx context.Context) (int, error) {
	if s == nil || s.db == nil || s.agent == nil || s.agent.site == nil {
		return 0, nil
	}
	issuer := s.siteCertIssuer()
	if issuer == nil {
		return 0, nil
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	certs, err := repo.ListCertificates(ctx)
	if err != nil {
		return 0, err
	}
	email, directory, err := s.agent.site.loadACMEAccountSettings()
	if err != nil {
		return 0, err
	}
	now := s.now()
	renewed := 0
	var errs []error
	for _, c := range certs {
		if ctx.Err() != nil {
			break
		}
		if due, _ := certificateNeedsRenewal(c, now); !due {
			continue
		}
		ok, err := s.renewDueCertificate(ctx, repo, issuer, c, email, directory, now)
		if err != nil {
			errs = append(errs, err)
			s.log.Warn("agent certificate renew failed", "site", c.SiteID, "err", err)
		}
		if ok {
			renewed++
		}
	}
	return renewed, errors.Join(errs...)
}

func (s *APIServer) renewDueCertificate(ctx context.Context, repo *siterepo.Repo,
	issuer certIssuer, c siterepo.Certificate, email, directory string, now time.Time) (bool, error) {
	site, err := repo.GetSite(ctx, c.SiteID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("certificate renew site %s: %w", c.SiteID, err)
	}
	if !site.TLS {
		return false, nil
	}
	domains := site.Domains
	if len(domains) == 0 {
		domains = c.Domains
	}
	if len(domains) == 0 {
		return false, nil
	}
	req, err := validateCertRequest(SiteCertRequest{
		SiteID: c.SiteID, Domains: domains, Email: email, Directory: directory,
	})
	if err != nil {
		msg := certRenewMessage(errorCode(err), err.Error())
		if saveErr := s.recordCertificateRenewFailure(ctx, repo, c, now, msg); saveErr != nil {
			return false, saveErr
		}
		return false, fmt.Errorf("certificate renew %s: %s", c.SiteID, msg)
	}
	unlock, ok := tryLockSiteUpdate(c.SiteID)
	if !ok {
		return false, nil
	}
	res := issuer.IssueCertificate(ctx, req)
	unlock()
	if !res.OK {
		msg := certRenewMessage(res.Code, res.Msg)
		if saveErr := s.recordCertificateRenewFailure(ctx, repo, c, now, msg); saveErr != nil {
			return false, saveErr
		}
		audit.Emit(ctx, audit.Event{Event: certRenewAuditEvent, Path: "site:" + c.SiteID,
			Extra: map[string]any{"ok": false, "error": msg}})
		return false, fmt.Errorf("certificate renew %s: %s", c.SiteID, msg)
	}
	if err := s.saveRenewedCertificate(ctx, repo, c, res, domains, now); err != nil {
		return false, err
	}
	s.log.Info("agent certificate renewed", "site", c.SiteID, "not_after", res.NotAfter.UTC())
	audit.Emit(ctx, audit.Event{Event: certRenewAuditEvent, Path: "site:" + c.SiteID,
		Extra: map[string]any{"ok": true, "serial": res.Serial, "not_after": res.NotAfter.UTC()}})
	return true, nil
}

func certRenewMessage(code, msg string) string {
	msg = strings.TrimSpace(msg)
	code = strings.TrimSpace(code)
	switch {
	case code == "" && msg == "":
		return certRenewFallbackError
	case code == "":
		return msg
	case msg == "":
		return code + ": " + certRenewFallbackError
	default:
		return code + ": " + msg
	}
}

// recordCertificateRenewFailure keeps the old certificate metadata (which is
// still serving) and records why the renewal failed. Status becomes expired only
// when the old certificate actually crossed NotAfter; otherwise it remains valid
// and the UI can show LastError as a warning.
func (s *APIServer) recordCertificateRenewFailure(ctx context.Context,
	repo *siterepo.Repo, c siterepo.Certificate, now time.Time, msg string) error {
	failed := c
	if failed.NotAfter.IsZero() {
		failed.Status = "error"
	} else if !now.Before(failed.NotAfter) {
		failed.Status = "expired"
	} else if failed.Status == "" || failed.Status == "error" {
		failed.Status = "valid"
	}
	failed.LastError = msg
	if err := repo.SaveCertificate(ctx, failed); err != nil {
		return fmt.Errorf("certificate renew %s: save failure: %w", c.SiteID, err)
	}
	return nil
}

func (s *APIServer) saveRenewedCertificate(ctx context.Context,
	repo *siterepo.Repo, old siterepo.Certificate, res SiteCertResult,
	fallbackDomains []string, now time.Time) error {
	domains := res.Domains
	if len(domains) == 0 {
		domains = fallbackDomains
	}
	primary := strings.TrimSpace(res.PrimaryDomain)
	if primary == "" && len(domains) > 0 {
		primary = domains[0]
	}
	if primary == "" {
		primary = old.PrimaryDomain
	}
	issued := old.IssuedAt
	if issued.IsZero() {
		issued = now
	}
	now = now.UTC()
	if err := repo.SaveCertificate(ctx, siterepo.Certificate{
		SiteID: old.SiteID, PrimaryDomain: primary, Domains: domains,
		Status: "valid", NotBefore: res.NotBefore.UTC(), NotAfter: res.NotAfter.UTC(),
		Serial: res.Serial, FingerprintSHA256: res.FingerprintSHA256,
		IssuedAt: issued.UTC(), RenewedAt: now,
	}); err != nil {
		return fmt.Errorf("certificate renew %s: save renewed row: %w", old.SiteID, err)
	}
	return nil
}

// CertificateRenewLoop runs one pass immediately, then one per interval until
// ctx is done. cmd/agent starts it after the API listener is up; tests call
// RenewDueCertificates directly instead of waiting on a ticker.
func (s *APIServer) CertificateRenewLoop(ctx context.Context, every time.Duration) {
	if s == nil {
		return
	}
	if every <= 0 {
		every = CertificateRenewEvery
	}
	s.certificateRenewPass(ctx, "startup")
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.certificateRenewPass(ctx, "periodic")
		}
	}
}

func (s *APIServer) certificateRenewPass(ctx context.Context, why string) {
	renewed, err := s.RenewDueCertificates(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.log.Warn("agent certificate renew pass", "when", why, "err", err)
		return
	}
	if renewed > 0 {
		s.log.Info("agent certificate renew pass", "when", why, "renewed", renewed)
	}
}
