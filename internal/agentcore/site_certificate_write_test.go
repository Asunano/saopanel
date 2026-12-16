package agentcore

// P3c tests for DELETE /v1/sites/{id}/certificates. The fixture is P3b-3's:
// a real agent database plus a real SiteManager whose certificate directory is
// a temp tree, so the point of the route — the row goes, the files stay — is
// asserted against real bytes and never the host's state/certs/.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

type siteCertWriteFixture struct {
	*siteCreateFixture
	certDir string
}

// newSiteCertWriteFixture seeds one site with one issued certificate row. The
// site comes from seedSite (a row, no rendered conf): the delete never reads a
// configuration file, so a full create would only add noise.
func newSiteCertWriteFixture(t *testing.T) *siteCertWriteFixture {
	t.Helper()
	fx := &siteCertWriteFixture{siteCreateFixture: newSiteCreateFixture(t)}
	fx.certDir = fx.mgr.opts.CertDir
	if err := os.MkdirAll(fx.certDir, 0o755); err != nil {
		t.Fatalf("cert dir: %v", err)
	}
	fx.seedSite(t, "blog")
	if err := siterepo.New(fx.db.SQL(), "n_test", fx.s.now).SaveCertificate(
		context.Background(), siterepo.Certificate{
			SiteID:        "blog",
			PrimaryDomain: "blog.example.com",
			Domains:       []string{"blog.example.com"},
			Status:        "issued",
		}); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	return fx
}

// doDelete sends one certificate DELETE with the auth header. The route takes
// no body: there is no resource version to precondition and risk=write needs no
// confirm.
func (fx *siteCertWriteFixture) doDelete(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete,
		apiPathSites+"/"+id+"/certificates", nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("X-Request-Id", "req_site_cert_delete_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

func (fx *siteCertWriteFixture) certCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_certificates WHERE site_id = ?`, id).Scan(&n); err != nil {
		t.Fatalf("count certificates %s: %v", id, err)
	}
	return n
}

// seedCertFiles writes the two files a real issue would have produced. The
// delete must leave both exactly as they were: the private key is not the
// database's to destroy.
func (fx *siteCertWriteFixture) seedCertFiles(t *testing.T, id string) map[string]string {
	t.Helper()
	files := map[string]string{
		filepath.Join(fx.certDir, id+".crt"): "-----BEGIN CERTIFICATE-----\nMIIB\n",
		filepath.Join(fx.certDir, id+".key"): "-----BEGIN PRIVATE KEY-----\nMIIE\n",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("seed %s: %v", path, err)
		}
	}
	return files
}

func (fx *siteCertWriteFixture) assertCertFilesIntact(t *testing.T, files map[string]string) {
	t.Helper()
	for path, want := range files {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("certificate file %s was removed: %v", path, err)
		}
		if string(got) != want {
			t.Fatalf("certificate file %s = %q, want %q", path, got, want)
		}
	}
}

// TestAPISiteCertificateDeleteRemovesMetadataOnly is the whole contract: the
// row and the read are gone, the files and the site row are not.
func TestAPISiteCertificateDeleteRemovesMetadataOnly(t *testing.T) {
	fx := newSiteCertWriteFixture(t)
	files := fx.seedCertFiles(t, "blog")

	rec := fx.doDelete(t, "blog")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.SiteCertificateDeleteResult](t, envelopeOf(t, rec))
	if !out.Removed {
		t.Fatalf("removed = false, want true: %s", rec.Body)
	}
	if n := fx.certCount(t, "blog"); n != 0 {
		t.Fatalf("certificate rows = %d, want 0", n)
	}
	// The parent survives: forgetting a certificate is not deleting a site.
	if n := fx.siteCount(t); n != 1 {
		t.Fatalf("site rows = %d, want 1", n)
	}
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet,
		apiPathSites+"/blog/certificates", apiTestToken, ""),
		http.StatusNotFound, "certificate_not_found")
	fx.assertCertFilesIntact(t, files)
}

// TestAPISiteCertificateDeleteNotFound pins the two 404s and the repeat. A
// second delete is the same certificate_not_found, never a 200 that would claim
// a second row was removed.
func TestAPISiteCertificateDeleteNotFound(t *testing.T) {
	fx := newSiteCertWriteFixture(t)
	fx.seedSite(t, "beta")

	wantAPIError(t, fx.doDelete(t, "nope"), http.StatusNotFound, "site_not_found")
	wantAPIError(t, fx.doDelete(t, "beta"), http.StatusNotFound, "certificate_not_found")

	if rec := fx.doDelete(t, "blog"); rec.Code != http.StatusOK {
		t.Fatalf("first delete status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	wantAPIError(t, fx.doDelete(t, "blog"), http.StatusNotFound, "certificate_not_found")
}

// TestAPISiteCertificateDeleteUnavailable is the fail-closed gate: a server
// without the agent database has no certificate rows, so the route answers 503
// sites_unavailable instead of running the approval layer against nothing.
func TestAPISiteCertificateDeleteUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodDelete, apiPathSites+"/blog/certificates", apiTestToken, "")
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}

// TestAPISiteCertificateDeleteWithoutSiteManager pins the gate: the route is
// metadata-only, so the agent database alone is enough. The read fixture has no
// SiteManager at all, and the delete must still succeed — gating on the file
// manager would hide a row this endpoint is perfectly able to forget.
func TestAPISiteCertificateDeleteWithoutSiteManager(t *testing.T) {
	fx := newSiteReadFixture(t)
	if fx.s.agent.site != nil {
		t.Fatal("fixture grew a SiteManager; the test no longer proves the gate")
	}
	rec := apiDo(t, fx.s, http.MethodDelete,
		apiPathSites+"/alpha/certificates", apiTestToken, "req_site_cert_delete_02")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if out := dataAs[agentapi.SiteCertificateDeleteResult](t, envelopeOf(t, rec)); !out.Removed {
		t.Fatalf("removed = false, want true: %s", rec.Body)
	}
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_certificates WHERE site_id = 'alpha'`).Scan(&n); err != nil {
		t.Fatalf("count certificates: %v", err)
	}
	if n != 0 {
		t.Fatalf("certificate rows = %d, want 0", n)
	}
}

// TestAPISiteCertificateDeleteMethodNotAllowed pins that DELETE is the only
// method that removes the row. The same path is still read by GET/HEAD and
// accepts the issue/renew POST, so the Allow list names all four and the
// remaining methods get one stable 405.
func TestAPISiteCertificateDeleteMethodNotAllowed(t *testing.T) {
	fx := newSiteCertWriteFixture(t)
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		rec := apiDo(t, fx.s, method, apiPathSites+"/blog/certificates", apiTestToken, "")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != "GET, HEAD, POST, DELETE" {
			t.Fatalf("%s Allow = %q, want GET, HEAD, POST, DELETE", method, got)
		}
	}
	if n := fx.certCount(t, "blog"); n != 1 {
		t.Fatalf("a rejected method changed rows: %d", n)
	}
}

// TestAPISiteCertificateSettingsOnlyPUT pins the routing of the certificate
// surface's second write: PUT .../certificates/settings is the only method the
// sub-resource has, and a deeper path or an unknown sibling is this surface's
// 404 rather than a fall-through. It lives here, with the other certificate
// write test, so both route tests sit in one file.
func TestAPISiteCertificateSettingsOnlyPUT(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)
	settingsPath := apiPathSites + "/blog/certificates/settings"

	for _, method := range []string{http.MethodGet, http.MethodPost,
		http.MethodDelete, http.MethodPatch} {
		rec := apiDo(t, fx.s, method, settingsPath, apiTestToken, "")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodPut {
			t.Fatalf("%s Allow = %q, want PUT", method, got)
		}
	}
	for _, path := range []string{settingsPath + "/x", apiPathSites + "/blog/certificates/issue"} {
		wantAPIError(t, apiDo(t, fx.s, http.MethodPut, path, apiTestToken, ""),
			http.StatusNotFound, "not_found")
	}
	// The certificate resource itself keeps its own method set: settings is a
	// child, not a second meaning of PUT on /certificates. POST is the
	// issue/renew route, which this PUT must not reach.
	rec := apiDo(t, fx.s, http.MethodPut, apiPathSites+"/blog/certificates", apiTestToken, "")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, HEAD, POST, DELETE" {
		t.Fatalf("certificates Put Allow = %q, want GET, HEAD, POST, DELETE", got)
	}
	if row := fx.flags(t, "blog"); row.version != 1 || row.force != 0 {
		t.Fatalf("a rejected method changed the row: %+v", row)
	}
}

// TestAPISiteCertificateSettingsUnavailable pins the fail-closed gate of the
// settings write: the route renders and applies a configuration, so a server
// without the SiteManager answers 503 sites_unavailable instead of running the
// six steps against a nil manager. The metadata-only DELETE on the parent path
// deliberately does not need it (see the test above), which is why the two
// routes gate on different readiness checks.
func TestAPISiteCertificateSettingsUnavailable(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	fx.s.agent.site = nil
	rec := apiDo(t, fx.s, http.MethodPut,
		apiPathSites+"/blog/certificates/settings", apiTestToken, "req_site_cert_settings_02")
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}
