package agentcore

// P3c tests for POST /v1/sites/{id}/certificates. The fixture is P3b-3's real
// agent database plus a real SiteManager whose nginx is /bin/true; only the
// ACME call is a fake, so the route's row/config state machine runs end to end
// and no test reaches the network.
//
// The two shapes are deliberately separate tests: a first issue flips TLS on
// and takes the site update's six steps (version+1, a new conf), while a
// renewal of an already-TLS site must not touch either counter or the file.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// fakeCertIssuer is the injectable seam. It records the one request the route
// made and returns the result the test chose.
type fakeCertIssuer struct {
	result SiteCertResult
	calls  int
	req    SiteCertRequest
}

func (f *fakeCertIssuer) IssueCertificate(_ context.Context, req SiteCertRequest) SiteCertResult {
	f.calls++
	f.req = req
	return f.result
}

// validCertResult is what a successful ACME call would report: one DNS name,
// a validity window and the two X.509 stamps the read surface exposes.
func validCertResult() SiteCertResult {
	return SiteCertResult{
		OK: true, PrimaryDomain: "blog.example.com",
		Domains:   []string{"blog.example.com"},
		NotBefore: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:  time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC),
		Serial:    "a1b2c3", FingerprintSHA256: "f00dfeed",
	}
}

type siteCertIssueFixture struct {
	*siteCreateFixture
	issuer *fakeCertIssuer
}

func newSiteCertIssueFixture(t *testing.T) *siteCertIssueFixture {
	t.Helper()
	fx := &siteCertIssueFixture{siteCreateFixture: newSiteCreateFixture(t)}
	fx.issuer = &fakeCertIssuer{result: validCertResult()}
	fx.s.certIssuer = fx.issuer
	return fx
}

// postIssue sends the body the route takes. No If-Match: issuing a certificate
// has no site precondition (the route serializes with the site lock instead).
func (fx *siteCertIssueFixture) postIssue(t *testing.T, id string, body any,
	idem string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost,
		apiPathSites+"/"+id+"/certificates", bytes.NewReader(jsonBytes(t, body)))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_cert_issue_01")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

type siteCertIssueRow struct{ tls, version, rv int }

func (fx *siteCertIssueFixture) siteRow(t *testing.T, id string) siteCertIssueRow {
	t.Helper()
	var row siteCertIssueRow
	if err := fx.db.SQL().QueryRow(
		`SELECT tls, version, resource_version FROM sp_sites WHERE id = ?`, id).
		Scan(&row.tls, &row.version, &row.rv); err != nil {
		t.Fatalf("site row %s: %v", id, err)
	}
	return row
}

func (fx *siteCertIssueFixture) certCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_certificates WHERE site_id = ?`, id).Scan(&n); err != nil {
		t.Fatalf("count certificates %s: %v", id, err)
	}
	return n
}

// assertIssueResponse checks the wire shape: 200, the wrapped certificate, the
// issuer's metadata and the same ETag the next GET would derive.
func assertIssueResponse(t *testing.T, rec *httptest.ResponseRecorder) agentapi.SiteCertificate {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	cert := dataAs[siteCertificateIssueResult](t, envelopeOf(t, rec)).Certificate
	if cert.SiteID != "blog" || cert.Status != "valid" ||
		cert.PrimaryDomain != "blog.example.com" ||
		len(cert.Domains) != 1 || cert.Domains[0] != "blog.example.com" {
		t.Fatalf("certificate = %+v", cert)
	}
	if cert.Serial != "a1b2c3" || cert.FingerprintSHA256 != "f00dfeed" {
		t.Fatalf("certificate stamps = %q/%q", cert.Serial, cert.FingerprintSHA256)
	}
	if cert.NotBefore == nil || cert.NotBefore.Unix() != 1796083200 ||
		cert.NotAfter == nil || cert.NotAfter.Unix() != 1803859200 {
		t.Fatalf("validity = %v..%v", cert.NotBefore, cert.NotAfter)
	}
	if cert.IssuedAt == nil || !cert.IssuedAt.Equal(apiTestNow) ||
		cert.RenewedAt == nil || !cert.RenewedAt.Equal(apiTestNow) {
		t.Fatalf("issued/renewed = %v/%v, want %v", cert.IssuedAt, cert.RenewedAt, apiTestNow)
	}
	if want := siteCertificateETag("blog", apiTestNow.UnixMilli()); cert.ETag != want {
		t.Fatalf("etag = %q, want %q", cert.ETag, want)
	}
	if got := rec.Header().Get("ETag"); got != cert.ETag {
		t.Fatalf("ETag header = %q, body = %q", got, cert.ETag)
	}
	return cert
}

// TestAPISiteCertificateIssueEnablesTLS is the whole first-issue contract: the
// certificate row is valid, the site turns TLS on, its configuration version
// and resource version each move by one, and the rendered conf is the HTTPS
// shape.
func TestAPISiteCertificateIssueEnablesTLS(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	// Seed through the real create: a site always has its current version row,
	// and CreatePending allocates the pending number from that history. A bare
	// seedSite row would have no version 1, which is a state no real site is in.
	if rec := fx.post(t, siteCreateBody(), true, "idem-site-cert-issue-seed"); rec.Code != http.StatusCreated {
		t.Fatalf("seed create status = %d (%s)", rec.Code, rec.Body)
	}
	rec := fx.postIssue(t, "blog", map[string]any{
		"email": "ops@example.com", "directory": "https://acme.example/dir",
	}, "idem-site-cert-issue-1")
	assertIssueResponse(t, rec)
	if fx.issuer.calls != 1 || fx.issuer.req.SiteID != "blog" ||
		fx.issuer.req.Email != "ops@example.com" ||
		fx.issuer.req.Directory != "https://acme.example/dir" ||
		len(fx.issuer.req.Domains) != 1 || fx.issuer.req.Domains[0] != "blog.example.com" {
		t.Fatalf("issuer call = %d/%+v", fx.issuer.calls, fx.issuer.req)
	}
	if row := fx.siteRow(t, "blog"); row != (siteCertIssueRow{tls: 1, version: 2, rv: 2}) {
		t.Fatalf("site row = %+v, want tls=1 version=2 rv=2", row)
	}
	conf, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf"))
	if err != nil {
		t.Fatalf("site conf: %v", err)
	}
	if !strings.Contains(string(conf), "listen 443 ssl") ||
		!strings.Contains(string(conf), "ssl_certificate ") {
		t.Fatalf("conf is not the TLS shape:\n%s", conf)
	}
	var status, tool string
	var base int
	if err := fx.db.SQL().QueryRow(`SELECT status, tool, base_version
		FROM sp_site_versions WHERE site_id = 'blog' AND version = 2`).
		Scan(&status, &tool, &base); err != nil {
		t.Fatalf("version row: %v", err)
	}
	if status != siterepo.StatusCurrent || tool != apiToolSitesCertificateIssue || base != 1 {
		t.Fatalf("version provenance = %q/%q/base %d", status, tool, base)
	}
}

// TestAPISiteCertificateIssueRenewalKeepsConfig pins the other half: a site
// already serving TLS gets a new certificate row, but neither row counter nor
// the configuration file may move (cert.go's Reload carries the same rule).
func TestAPISiteCertificateIssueRenewalKeepsConfig(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	if rec := fx.post(t, tlsSiteBody(), true, "idem-site-cert-issue-tls"); rec.Code != http.StatusCreated {
		t.Fatalf("seed TLS create status = %d (%s)", rec.Code, rec.Body)
	}
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	if err := repo.SaveCertificate(context.Background(), siterepo.Certificate{
		SiteID: "blog", PrimaryDomain: "blog.example.com",
		Domains: []string{"blog.example.com"}, Status: "valid",
		Serial: "old-serial", IssuedAt: apiTestNow.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	before := fx.siteRow(t, "blog")
	confPath := filepath.Join(fx.conf, "blog.conf")
	confBefore, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("seed conf: %v", err)
	}

	assertIssueResponse(t, fx.postIssue(t, "blog",
		map[string]any{"email": "ops@example.com"}, "idem-site-cert-issue-2"))
	if after := fx.siteRow(t, "blog"); after != before {
		t.Fatalf("renewal moved the site row: %+v -> %+v", before, after)
	}
	confAfter, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("conf after renewal: %v", err)
	}
	if string(confAfter) != string(confBefore) {
		t.Fatalf("renewal rewrote the configuration")
	}
	cert, err := repo.GetCertificate(context.Background(), "blog")
	if err != nil {
		t.Fatalf("certificate after renewal: %v", err)
	}
	if cert.Serial != "a1b2c3" || !cert.IssuedAt.Equal(apiTestNow) ||
		!cert.RenewedAt.Equal(apiTestNow) {
		t.Fatalf("certificate was not renewed: %+v", cert)
	}
}

// TestAPISiteCertificateIssueFailureWritesNothing pins the issuer refusal: 422
// with the issuer's own code, no certificate row and no site change.
func TestAPISiteCertificateIssueFailureWritesNothing(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	fx.seedSite(t, "blog")
	fx.issuer.result = SiteCertResult{OK: false, Code: "acme_failed", Msg: "dns lookup failed"}
	err := wantAPIError(t, fx.postIssue(t, "blog",
		map[string]any{"email": "ops@example.com"}, "idem-site-cert-issue-3"),
		http.StatusUnprocessableEntity, "acme_failed")
	if !strings.Contains(err.Message, "dns lookup failed") {
		t.Fatalf("message = %q", err.Message)
	}
	if n := fx.certCount(t, "blog"); n != 0 {
		t.Fatalf("certificate rows = %d, want 0", n)
	}
	if row := fx.siteRow(t, "blog"); row != (siteCertIssueRow{tls: 0, version: 1, rv: 1}) {
		t.Fatalf("site row changed: %+v", row)
	}
}

// TestAPISiteCertificateIssueDomainRequired refuses a site with no domains
// before the issuer is called: a certificate for nothing is not an ACME error,
// it is a request the site cannot satisfy.
func TestAPISiteCertificateIssueDomainRequired(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	if _, err := siterepo.New(fx.db.SQL(), "n_test", fx.s.now).CreateSite(
		context.Background(), siterepo.Site{ID: "nodomain", Name: "nodomain"}); err != nil {
		t.Fatalf("seed domainless site: %v", err)
	}
	wantAPIError(t, fx.postIssue(t, "nodomain",
		map[string]any{"email": "ops@example.com"}, "idem-site-cert-issue-4"),
		http.StatusUnprocessableEntity, "tls_domain_required")
	if fx.issuer.calls != 0 {
		t.Fatalf("issuer called %d times for a site without domains", fx.issuer.calls)
	}
	if n := fx.certCount(t, "nodomain"); n != 0 {
		t.Fatalf("certificate rows = %d, want 0", n)
	}
}

// TestAPISiteCertificateIssueUnknownSite pins the parent 404. The issuer must
// not run, because the certificate directory is named after a site row.
func TestAPISiteCertificateIssueUnknownSite(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	wantAPIError(t, fx.postIssue(t, "ghost",
		map[string]any{"email": "ops@example.com"}, "idem-site-cert-issue-5"),
		http.StatusNotFound, "site_not_found")
	if fx.issuer.calls != 0 {
		t.Fatalf("issuer called %d times for an unknown site", fx.issuer.calls)
	}
}

// TestAPISiteCertificateIssueUnavailable is the fail-closed gate: without the
// agent database there is no site to read and no issuer to trust.
func TestAPISiteCertificateIssueUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	req := httptest.NewRequest(http.MethodPost, apiPathSites+"/blog/certificates",
		bytes.NewReader(jsonBytes(t, map[string]any{"email": "ops@example.com"})))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}

// TestAPISiteCertificateIssueMethodNotAllowed pins the route's method set: POST
// is the issue, GET/HEAD the read and DELETE the metadata removal; PUT and
// PATCH have no meaning on the certificate itself.
func TestAPISiteCertificateIssueMethodNotAllowed(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	fx.seedSite(t, "blog")
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		rec := apiDo(t, fx.s, method, apiPathSites+"/blog/certificates", apiTestToken, "")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != "GET, HEAD, POST, DELETE" {
			t.Fatalf("%s Allow = %q, want GET, HEAD, POST, DELETE", method, got)
		}
	}
	if row := fx.siteRow(t, "blog"); row != (siteCertIssueRow{tls: 0, version: 1, rv: 1}) {
		t.Fatalf("a rejected method changed the site: %+v", row)
	}
}

func TestAPISiteCertificateIssueAcceptsIPDomain(t *testing.T) {
	fx := newSiteCertIssueFixture(t)
	body := tlsSiteBody()
	body["id"] = "ip-site"
	body["domains"] = []string{"106.52.84.51"}
	if rec := fx.post(t, body, true, "idem-site-cert-issue-ip"); rec.Code != http.StatusCreated {
		t.Fatalf("seed IP TLS site = %d (%s)", rec.Code, rec.Body)
	}
	fx.issuer.result = SiteCertResult{
		OK: true, PrimaryDomain: "106.52.84.51", Domains: []string{"106.52.84.51"},
		NotBefore: apiTestNow, NotAfter: apiTestNow.Add(160 * time.Hour),
		Serial: "ip-serial", FingerprintSHA256: "ip-fp",
	}
	rec := fx.postIssue(t, "ip-site", map[string]any{"email": "ops@example.com"}, "idem-site-cert-issue-ip-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("IP issue = %d (%s)", rec.Code, rec.Body)
	}
	if fx.issuer.calls != 1 || len(fx.issuer.req.Domains) != 1 ||
		fx.issuer.req.Domains[0] != "106.52.84.51" {
		t.Fatalf("issuer request = %+v", fx.issuer.req)
	}
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	cert, err := repo.GetCertificate(context.Background(), "ip-site")
	if err != nil {
		t.Fatal(err)
	}
	if cert.Serial != "ip-serial" || len(cert.Domains) != 1 || cert.Domains[0] != "106.52.84.51" {
		t.Fatalf("IP certificate row = %+v", cert)
	}
}
