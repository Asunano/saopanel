package site

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

type fakeCerts struct {
	mu sync.Mutex
	m  map[string]sitemodel.Certificate
}

func newFakeCerts() *fakeCerts {
	return &fakeCerts{m: map[string]sitemodel.Certificate{}}
}

func (f *fakeCerts) SaveCertificate(_ context.Context, c sitemodel.Certificate) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[c.SiteID] = c
	return nil
}

func (f *fakeCerts) GetCertificate(_ context.Context, siteID string) (sitemodel.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.m[siteID]
	if !ok {
		return sitemodel.Certificate{}, sitemodel.ErrCertificateNotFound
	}
	return c, nil
}

func (f *fakeCerts) ListCertificates(context.Context) ([]sitemodel.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sitemodel.Certificate, 0, len(f.m))
	for _, c := range f.m {
		out = append(out, c)
	}
	return out, nil
}

func newCertModule(t *testing.T) (*Module, *fakeStore, *fakeCerts, *fakeNode) {
	t.Helper()
	m, st, _, _, _, node := newChangeModule(t)
	certs := newFakeCerts()
	m.deps.Certificates = certs
	m.deps.AcmeEmail = "acme-test@saopanel.local"
	m.deps.AcmeDirectory = "https://127.0.0.1:14000/dir"
	m.deps.HTTPPort = 5002
	m.deps.TLSPort = 8443
	m.deps.AcmeRoot = paths.Acme()
	m.deps.CertDir = paths.Certs()
	return m, st, certs, node
}

func createCertSite(t *testing.T, m *Module, st *fakeStore) {
	t.Helper()
	if _, err := m.Change(context.Background(), ChangeInput{
		Site:  sitemodel.Site{ID: "blog", Domains: []string{"example.com"}},
		Actor: "panel", Tool: "site.save",
	}); err != nil {
		t.Fatalf("create site: %v", err)
	}
	if _, err := st.Get(context.Background(), "blog"); err != nil {
		t.Fatalf("site was not created: %v", err)
	}
}

// TestIssueRendersTLSAfterTheCertificate: the first issue is HTTP-only, then
// the site row gets TLS and a new configuration version with the cert paths.
func TestIssueRendersTLSAfterTheCertificate(t *testing.T) {
	m, st, certs, node := newCertModule(t)
	createCertSite(t, m, st)
	view, err := m.IssueCertificate(context.Background(), "blog", "panel", "site.ssl.issue")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if view.Status != sitemodel.CertificateValid || view.NotAfter == nil || view.PrimaryDomain != "example.com" {
		t.Fatalf("certificate view = %+v", view)
	}
	site, err := st.Get(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if !site.TLS || site.TemplateVersion != 2 {
		t.Fatalf("site did not switch to TLS: %+v", site)
	}
	if node.count("site.certIssue") != 1 {
		t.Fatalf("certIssue calls = %d", node.count("site.certIssue"))
	}
	last := node.confs[len(node.confs)-1]
	for _, want := range []string{
		"listen 8443 ssl;",
		"ssl_certificate " + paths.Certs() + "/example.com/fullchain.pem;",
		"location ^~ /.well-known/acme-challenge/",
	} {
		if !strings.Contains(last, want) {
			t.Fatalf("the TLS configuration is missing %q:\n%s", want, last)
		}
	}
	if c, err := certs.GetCertificate(context.Background(), "blog"); err != nil || c.Status != sitemodel.CertificateValid {
		t.Fatalf("metadata = %+v, %v", c, err)
	}
}

// TestRenewDoesNotAllocateAVersion: renewal changes bytes on disk, not the
// configuration, so sp_sites.version and the version list stay put.
func TestRenewDoesNotAllocateAVersion(t *testing.T) {
	m, st, _, node := newCertModule(t)
	createCertSite(t, m, st)
	if _, err := m.IssueCertificate(context.Background(), "blog", "panel", "site.ssl.issue"); err != nil {
		t.Fatal(err)
	}
	before, _ := st.Get(context.Background(), "blog")
	confsBefore := len(node.confs)
	view, err := m.RenewCertificate(context.Background(), "blog", "panel", "site.ssl.renew")
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if view.RenewedAt == nil {
		t.Fatal("renewed_at was not recorded")
	}
	after, _ := st.Get(context.Background(), "blog")
	if after.Version != before.Version {
		t.Fatalf("version moved %d -> %d on renewal", before.Version, after.Version)
	}
	if len(node.confs) != confsBefore {
		t.Fatalf("renewal wrote a configuration: %d -> %d", confsBefore, len(node.confs))
	}
	if node.count("site.certRenew") != 1 {
		t.Fatalf("certRenew calls = %d", node.count("site.certRenew"))
	}
}

// TestIssueUpgradesV1ToHTTPOnlyFirst: an old site has no challenge location,
// so it must be rendered as v2 HTTP-only before ACME is asked. The TLS block
// only appears after the certificate exists.
func TestIssueUpgradesV1ToHTTPOnlyFirst(t *testing.T) {
	m, _, _, node := newCertModule(t)
	if _, err := m.Change(context.Background(), ChangeInput{
		Site: sitemodel.Site{ID: "blog", Domains: []string{"example.com"},
			TemplateVersion: 1},
		Actor: "panel", Tool: "site.save",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.IssueCertificate(context.Background(), "blog", "panel", "site.ssl.issue"); err != nil {
		t.Fatal(err)
	}
	if len(node.confs) != 3 {
		t.Fatalf("configurations = %d, want v1, HTTP-only v2, TLS v2", len(node.confs))
	}
	if !strings.Contains(node.confs[1], "location ^~ /.well-known/acme-challenge/") ||
		strings.Contains(node.confs[1], " ssl;") {
		t.Fatalf("the pre-issue config is not HTTP-only v2:\n%s", node.confs[1])
	}
	if !strings.Contains(node.confs[2], "listen 8443 ssl;") {
		t.Fatalf("the final config has no TLS block:\n%s", node.confs[2])
	}
}

// TestRenewFailureKeepsTheOldDates: the agent keeps the old files, and the
// metadata must keep saying when the old certificate expires.
func TestRenewFailureKeepsTheOldDates(t *testing.T) {
	m, st, certs, node := newCertModule(t)
	createCertSite(t, m, st)
	if _, err := m.IssueCertificate(context.Background(), "blog", "panel", "site.ssl.issue"); err != nil {
		t.Fatal(err)
	}
	before, _ := certs.GetCertificate(context.Background(), "blog")
	node.certRenewErr = errors.New("acme boom")
	view, err := m.RenewCertificate(context.Background(), "blog", "panel", "site.ssl.renew")
	if err == nil {
		t.Fatal("renew succeeded")
	}
	if view.Status != sitemodel.CertificateError {
		t.Fatalf("status = %s, want error", view.Status)
	}
	after, _ := certs.GetCertificate(context.Background(), "blog")
	if !after.NotAfter.Equal(before.NotAfter) {
		t.Fatalf("the old expiry was lost: %v -> %v", before.NotAfter, after.NotAfter)
	}
	if after.LastError == "" {
		t.Fatal("the failure was not recorded")
	}
}

func TestIssueNeedsAnACMEEmail(t *testing.T) {
	m, st, _, _ := newCertModule(t)
	m.deps.AcmeEmail = ""
	createCertSite(t, m, st)
	if _, err := m.IssueCertificate(context.Background(), "blog", "panel", "site.ssl.issue"); err == nil {
		t.Fatal("issue without an email succeeded")
	}
}

func TestIssueRefusesAnIPAddress(t *testing.T) {
	m, st, _, node := newCertModule(t)
	if _, err := m.Change(context.Background(), ChangeInput{
		Site:  sitemodel.Site{ID: "speed", Domains: []string{"23.94.128.9"}},
		Actor: "panel", Tool: "site.save",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(context.Background(), "speed"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.IssueCertificate(context.Background(), "speed", "panel", "site.ssl.issue"); err == nil {
		t.Fatal("an IP certificate was accepted")
	}
	if node.count("site.certIssue") != 0 {
		t.Fatal("the agent was asked for an IP certificate")
	}
}

func TestSettingsNeedTLS(t *testing.T) {
	m, st, _, _ := newCertModule(t)
	createCertSite(t, m, st)
	if _, err := m.UpdateCertificateSettings(context.Background(), "blog", true, true, "panel", "site.ssl.settings"); err == nil {
		t.Fatal("settings were accepted without TLS")
	}
}
