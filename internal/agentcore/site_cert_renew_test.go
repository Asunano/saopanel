package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
)

func TestCertificateRenewalWindow(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	ipCert := siterepo.Certificate{
		Domains: []string{"106.52.84.51"}, NotBefore: now,
		NotAfter: now.Add(160 * time.Hour), Status: "valid",
	}
	if due, short := certificateNeedsRenewal(ipCert, now); due || !short {
		t.Fatalf("fresh IP cert due=%v short=%v, want false/true", due, short)
	}
	ipCert.NotAfter = now.Add(48 * time.Hour)
	if due, _ := certificateNeedsRenewal(ipCert, now); !due {
		t.Fatal("IP cert inside 48h window was not due")
	}
	dnsCert := siterepo.Certificate{
		Domains: []string{"example.com"}, NotBefore: now,
		NotAfter: now.Add(90 * 24 * time.Hour), Status: "valid",
	}
	if due, short := certificateNeedsRenewal(dnsCert, now); due || short {
		t.Fatalf("fresh DNS cert due=%v short=%v, want false/false", due, short)
	}
	dnsCert.NotAfter = now.Add(20 * 24 * time.Hour)
	if due, _ := certificateNeedsRenewal(dnsCert, now); !due {
		t.Fatal("DNS cert inside 30d window was not due")
	}
}

func TestRenewDueCertificatesRenewsIPWithShortLivedProfile(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	body := tlsSiteBody()
	body["id"] = "ip-site"
	body["domains"] = []string{"106.52.84.51"}
	if rec := fx.post(t, body, true, "idem-site-cert-renew-ip-seed"); rec.Code != 201 {
		t.Fatalf("seed IP TLS site = %d (%s)", rec.Code, rec.Body)
	}
	if err := fx.mgr.saveACMEAccountSettings("ops@example.com", "https://acme.example/dir"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	oldIssued := apiTestNow.Add(-5 * 24 * time.Hour)
	if err := repo.SaveCertificate(ctx, siterepo.Certificate{
		SiteID: "ip-site", PrimaryDomain: "106.52.84.51", Domains: []string{"106.52.84.51"},
		Status: "valid", NotBefore: oldIssued, NotAfter: apiTestNow.Add(24 * time.Hour),
		Serial: "old-serial", FingerprintSHA256: "old-fp", IssuedAt: oldIssued, RenewedAt: oldIssued,
	}); err != nil {
		t.Fatal(err)
	}
	fx.issuer.result = SiteCertResult{
		OK: true, PrimaryDomain: "106.52.84.51", Domains: []string{"106.52.84.51"},
		NotBefore: apiTestNow, NotAfter: apiTestNow.Add(160 * time.Hour),
		Serial: "new-serial", FingerprintSHA256: "new-fp",
	}
	renewed, err := fx.s.RenewDueCertificates(ctx)
	if err != nil || renewed != 1 {
		t.Fatalf("renew = %d/%v, want 1/nil", renewed, err)
	}
	if fx.issuer.calls != 1 {
		t.Fatalf("issuer calls = %d, want 1", fx.issuer.calls)
	}
	req := fx.issuer.req
	if req.Profile != "shortlived" || req.Email != "ops@example.com" ||
		req.Directory != "https://acme.example/dir" ||
		len(req.Domains) != 1 || req.Domains[0] != "106.52.84.51" {
		t.Fatalf("renew request = %+v", req)
	}
	cert, err := repo.GetCertificate(ctx, "ip-site")
	if err != nil {
		t.Fatal(err)
	}
	if cert.Status != "valid" || cert.Serial != "new-serial" || cert.FingerprintSHA256 != "new-fp" ||
		cert.LastError != "" || !cert.RenewedAt.Equal(apiTestNow) || !cert.IssuedAt.Equal(oldIssued) {
		t.Fatalf("renewed certificate = %+v", cert)
	}
	if after := fx.siteRow(t, "ip-site"); after != (siteCertIssueRow{tls: 1, version: 1, rv: 1}) {
		t.Fatalf("renewal moved the site row: %+v", after)
	}
}

func TestRenewDueCertificatesSkipsFreshIPAndRenewsDNS(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	if rec := fx.post(t, tlsSiteBody(), true, "idem-site-cert-renew-dns-seed"); rec.Code != 201 {
		t.Fatalf("seed DNS TLS site = %d (%s)", rec.Code, rec.Body)
	}
	if err := fx.mgr.saveACMEAccountSettings("ops@example.com", ""); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	oldIssued := apiTestNow.Add(-70 * 24 * time.Hour)
	if err := repo.SaveCertificate(ctx, siterepo.Certificate{
		SiteID: "blog", PrimaryDomain: "blog.example.com", Domains: []string{"blog.example.com"},
		Status: "valid", NotBefore: oldIssued, NotAfter: apiTestNow.Add(20 * 24 * time.Hour),
		Serial: "old-serial", IssuedAt: oldIssued,
	}); err != nil {
		t.Fatal(err)
	}
	// Also seed a fresh IP certificate for another site: it must not be renewed.
	ipBody := tlsSiteBody()
	ipBody["id"] = "ip-fresh"
	ipBody["domains"] = []string{"203.0.113.9"}
	if rec := fx.post(t, ipBody, true, "idem-site-cert-renew-fresh-ip"); rec.Code != 201 {
		t.Fatalf("seed fresh IP site = %d (%s)", rec.Code, rec.Body)
	}
	if err := repo.SaveCertificate(ctx, siterepo.Certificate{
		SiteID: "ip-fresh", PrimaryDomain: "203.0.113.9", Domains: []string{"203.0.113.9"},
		Status: "valid", NotBefore: apiTestNow.Add(-5 * 24 * time.Hour),
		NotAfter: apiTestNow.Add(160 * time.Hour), Serial: "fresh-ip",
	}); err != nil {
		t.Fatal(err)
	}
	fx.issuer.result = SiteCertResult{
		OK: true, PrimaryDomain: "blog.example.com", Domains: []string{"blog.example.com"},
		NotBefore: apiTestNow, NotAfter: apiTestNow.Add(90 * 24 * time.Hour),
		Serial: "new-dns", FingerprintSHA256: "new-fp",
	}
	renewed, err := fx.s.RenewDueCertificates(ctx)
	if err != nil || renewed != 1 || fx.issuer.calls != 1 {
		t.Fatalf("renew = %d/%v calls=%d", renewed, err, fx.issuer.calls)
	}
	if fx.issuer.req.SiteID != "blog" || fx.issuer.req.Profile != "" || fx.issuer.req.Email != "ops@example.com" {
		t.Fatalf("DNS renew request = %+v", fx.issuer.req)
	}
}

func TestRenewDueCertificatesFailurePreservesCertificateAndBacksOff(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	body := tlsSiteBody()
	body["id"] = "ip-fail"
	body["domains"] = []string{"106.52.84.51"}
	if rec := fx.post(t, body, true, "idem-site-cert-renew-fail-seed"); rec.Code != 201 {
		t.Fatalf("seed IP TLS site = %d (%s)", rec.Code, rec.Body)
	}
	if err := fx.mgr.saveACMEAccountSettings("ops@example.com", ""); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	oldIssued := apiTestNow.Add(-5 * 24 * time.Hour)
	oldNotAfter := apiTestNow.Add(24 * time.Hour)
	if err := repo.SaveCertificate(ctx, siterepo.Certificate{
		SiteID: "ip-fail", PrimaryDomain: "106.52.84.51", Domains: []string{"106.52.84.51"},
		Status: "valid", NotBefore: oldIssued, NotAfter: oldNotAfter,
		Serial: "old-serial", FingerprintSHA256: "old-fp", IssuedAt: oldIssued,
	}); err != nil {
		t.Fatal(err)
	}
	fx.issuer.result = SiteCertResult{OK: false, Code: "acme_failed", Msg: "challenge failed"}
	renewed, err := fx.s.RenewDueCertificates(ctx)
	if err == nil || renewed != 0 || fx.issuer.calls != 1 || !strings.Contains(err.Error(), "acme_failed") {
		t.Fatalf("failure renew = %d/%v calls=%d", renewed, err, fx.issuer.calls)
	}
	cert, err := repo.GetCertificate(ctx, "ip-fail")
	if err != nil {
		t.Fatal(err)
	}
	if cert.Status != "valid" || cert.Serial != "old-serial" ||
		!cert.NotAfter.Equal(oldNotAfter) || !strings.Contains(cert.LastError, "acme_failed") {
		t.Fatalf("failed renewal row = %+v", cert)
	}
	// The backoff gate prevents an immediate hourly retry.
	if _, err := fx.s.RenewDueCertificates(ctx); err != nil || fx.issuer.calls != 1 {
		t.Fatalf("immediate retry err=%v calls=%d", err, fx.issuer.calls)
	}
	// After the backoff, the next loop attempt runs again.
	fx.s.now = func() time.Time { return apiTestNow.Add(7 * time.Hour) }
	fx.issuer.result = SiteCertResult{OK: false, Code: "acme_failed", Msg: "still failing"}
	if _, err := fx.s.RenewDueCertificates(ctx); err == nil || fx.issuer.calls != 2 {
		t.Fatalf("post-backoff retry err=%v calls=%d", err, fx.issuer.calls)
	}
}

func TestACMEAccountSettingsRoundTrip(t *testing.T) {
	m, _, dir := newTestSite(t)
	m.opts.AcmeRoot = filepath.Join(dir, "acme")
	if err := m.saveACMEAccountSettings(" ops@example.com ", "https://acme.example/dir"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.opts.AcmeRoot, acmeAccountSettingsName)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("account settings mode = %o, want 0600", fi.Mode().Perm())
	}
	email, directory, err := m.loadACMEAccountSettings()
	if err != nil || email != "ops@example.com" || directory != "https://acme.example/dir" {
		t.Fatalf("settings = %q/%q/%v", email, directory, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	email, directory, err = m.loadACMEAccountSettings()
	if err != nil || email != "" || directory != "" {
		t.Fatalf("missing settings = %q/%q/%v", email, directory, err)
	}
}
