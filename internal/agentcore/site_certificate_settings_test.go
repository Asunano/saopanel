package agentcore

// P3c tests for PUT /v1/sites/{id}/certificates/settings. The fixture is P3b-3's
// real agent database plus a real SiteManager whose nginx is /bin/true, so the
// six-step write runs end to end and the assertions are about rows, files and
// version history — not about a stub.
//
// Every test seeds its site through POST /v1/sites: a settings write renders
// the HTTPS or HSTS block, which needs a TLS site, and only a real create
// produces the row, the current version and the file the route then replaces.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// siteCertSettingsFixture is P3b-4's update fixture with the two extra seeds
// this route needs: a TLS site (the HTTPS block) and a certificate row (which
// must not move).
type siteCertSettingsFixture struct{ *siteUpdateFixture }

func newSiteCertSettingsFixture(t *testing.T) *siteCertSettingsFixture {
	t.Helper()
	return &siteCertSettingsFixture{siteUpdateFixture: newSiteUpdateFixture(t)}
}

// tlsSiteBody is the same static create with tls on. The template resolves to
// static@2, which is the only static template that renders the TLS block.
func tlsSiteBody() map[string]any {
	body := siteCreateBody()
	body["tls"] = true
	return body
}

func (fx *siteCertSettingsFixture) createTLSBlog(t *testing.T) {
	t.Helper()
	rec := fx.post(t, tlsSiteBody(), true, "idem-site-cert-settings-seed-tls")
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed TLS create status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
}

// seedCertificate records one issued certificate for the site, so the test can
// prove the settings write leaves the certificate row (and its ETag) alone.
func (fx *siteCertSettingsFixture) seedCertificate(t *testing.T, id string) agentapi.SiteCertificate {
	t.Helper()
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	if err := repo.SaveCertificate(context.Background(), siterepo.Certificate{
		SiteID: id, PrimaryDomain: id + ".example.com",
		Domains: []string{id + ".example.com"}, Status: "valid",
	}); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	cert, err := repo.GetCertificate(context.Background(), id)
	if err != nil {
		t.Fatalf("read seeded certificate: %v", err)
	}
	// The read surface's row is the unit the test compares; a second read after
	// the write must match it field for field.
	return agentapi.SiteCertificate{
		SiteID: cert.SiteID, Status: cert.Status,
		PrimaryDomain: cert.PrimaryDomain, UpdatedAt: cert.UpdatedAt,
		ETag: siteCertificateETag(cert.SiteID, cert.UpdatedAt.UnixMilli()),
	}
}

// putSettings sends the body the route takes. The path is the only difference
// from the site replace, so a missing header here is the same 428 there.
func (fx *siteCertSettingsFixture) putSettings(t *testing.T, id string, body any,
	ifMatch, idemKey string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut,
		apiPathSites+"/"+id+"/certificates/settings", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_cert_settings_01")
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// settingsRow is the part of sp_sites this route writes, read in column order.
type settingsRow struct {
	tls, force, hsts int
	version, rv      int
}

func (fx *siteCertSettingsFixture) flags(t *testing.T, id string) settingsRow {
	t.Helper()
	var s settingsRow
	if err := fx.db.SQL().QueryRow(
		`SELECT tls, force_https, hsts, version, resource_version
		   FROM sp_sites WHERE id = ?`, id).
		Scan(&s.tls, &s.force, &s.hsts, &s.version, &s.rv); err != nil {
		t.Fatalf("site flags %s: %v", id, err)
	}
	return s
}

// assertFlagsRefused proves a refused request left the flags, the counters, the
// history and the file exactly as the caller read them.
func (fx *siteCertSettingsFixture) assertFlagsRefused(t *testing.T, want settingsRow,
	oldConf string, versions int) {
	t.Helper()
	if row := fx.flags(t, "blog"); row != want {
		t.Fatalf("site flags = %+v after a refused write, want %+v", row, want)
	}
	if n := len(fx.versionRows(t, "blog")); n != versions {
		t.Fatalf("version rows = %d after a refused write, want %d", n, versions)
	}
	if now := fx.confFile(t, "blog"); now != oldConf {
		t.Fatalf("conf changed after a refused write")
	}
}

// assertSettingsOK checks the 200 envelope of one accepted switch, so each test
// can then assert only the flags it is about.
func assertSettingsOK(t *testing.T, rec *httptest.ResponseRecorder) agentapi.Site {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	return dataAs[agentapi.Site](t, env)
}

// assertSettingsCommitted checks the row, the history and the file after an
// accepted switch: both counters moved once, the file carries the redirect and
// the live version row is sites.update's.
func (fx *siteCertSettingsFixture) assertSettingsCommitted(t *testing.T, oldConf string) {
	t.Helper()
	if row := fx.flags(t, "blog"); row != (settingsRow{tls: 1, force: 1, version: 2, rv: 2}) {
		t.Fatalf("stored flags = %+v, want force on at version 2/2", row)
	}
	conf := fx.confFile(t, "blog")
	if conf == oldConf || !bytes.Contains([]byte(conf), []byte("return 301")) {
		t.Fatalf("conf was not re-rendered with the redirect")
	}
	versions := fx.versionRows(t, "blog")
	if len(versions) != 2 {
		t.Fatalf("version rows = %d, want 2", len(versions))
	}
	live := versions[1]
	if live.status != siterepo.StatusCurrent || live.base != 1 ||
		live.tool != apiToolSitesUpdate || live.actor != apiLocalAdminActor {
		t.Fatalf("version 2 row = %+v, want current/base 1/sites.update", live)
	}
	if live.conf != conf {
		t.Fatalf("version 2 conf differs from the file on disk")
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions = %d, want 0", n)
	}
}

// assertCertificateIntact checks the one row this write must not touch: its
// updated_at is its ETag, and force HTTPS re-issues nothing.
func (fx *siteCertSettingsFixture) assertCertificateIntact(t *testing.T,
	before agentapi.SiteCertificate) {
	t.Helper()
	repo := siterepo.New(fx.db.SQL(), "n_test", fx.s.now)
	cert, err := repo.GetCertificate(context.Background(), "blog")
	if err != nil {
		t.Fatalf("read certificate after the write: %v", err)
	}
	if cert.Status != before.Status || !cert.UpdatedAt.Equal(before.UpdatedAt) ||
		siteCertificateETag(cert.SiteID, cert.UpdatedAt.UnixMilli()) != before.ETag {
		t.Fatalf("certificate row moved: %+v, want %+v", cert, before)
	}
}

// TestAPISiteCertificateSettingsSuccess is the whole contract of one accepted
// switch: the flag, a single bump of both counters, a rendered redirect, one
// committed version recorded against sites.update, an untouched certificate row
// and a read that agrees.
func TestAPISiteCertificateSettingsSuccess(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)
	certBefore := fx.seedCertificate(t, "blog")
	oldConf := fx.confFile(t, "blog")

	rec := fx.putSettings(t, "blog", map[string]any{"force_https": true},
		`"site:blog:1"`, "idem-site-cert-settings-force")
	out := assertSettingsOK(t, rec)
	if !out.ForceHTTPS || out.HSTS || !out.TLS {
		t.Fatalf("flags = force %v hsts %v tls %v, want force only", out.ForceHTTPS, out.HSTS, out.TLS)
	}
	if out.Version != 2 || out.ConfigVersion != 2 || out.ETag != `"site:blog:2"` {
		t.Fatalf("counters = version %d config %d etag %q, want 2/2 \"site:blog:2\"",
			out.Version, out.ConfigVersion, out.ETag)
	}
	if got := rec.Header().Get("ETag"); got != out.ETag {
		t.Fatalf("ETag header = %q, body etag = %q", got, out.ETag)
	}
	fx.assertSettingsCommitted(t, oldConf)
	fx.assertCertificateIntact(t, certBefore)

	// The read surface answers the flag the write committed, so the answer is
	// the resource and not a private copy of it.
	read := dataAs[agentapi.Site](t, envelopeOf(t,
		apiDo(t, fx.s, http.MethodGet, apiPathSites+"/blog", apiTestToken, "")))
	if !read.ForceHTTPS || read.Version != 2 {
		t.Fatalf("read after the write = %+v, want force_https at version 2", read)
	}
}

// TestAPISiteCertificateSettingsPatchesOneField pins the patch semantics: an
// absent field keeps its stored value, so setting hsts and then force_https
// must end with both on and the hsts decision still in place.
func TestAPISiteCertificateSettingsPatchesOneField(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)

	rec := fx.putSettings(t, "blog", map[string]any{"hsts": true},
		`"site:blog:1"`, "idem-site-cert-settings-hsts")
	if rec.Code != http.StatusOK {
		t.Fatalf("hsts status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if out := dataAs[agentapi.Site](t, envelopeOf(t, rec)); out.HSTS != true ||
		out.ForceHTTPS != false {
		t.Fatalf("after hsts = %+v, want hsts on and force off", out)
	}

	rec = fx.putSettings(t, "blog", map[string]any{"force_https": true},
		`"site:blog:2"`, "idem-site-cert-settings-force2")
	if rec.Code != http.StatusOK {
		t.Fatalf("force status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if out := dataAs[agentapi.Site](t, envelopeOf(t, rec)); !out.HSTS || !out.ForceHTTPS ||
		out.Version != 3 || out.ConfigVersion != 3 {
		t.Fatalf("after force = %+v, want both flags on at version 3", out)
	}
	conf := fx.confFile(t, "blog")
	for _, want := range []string{"return 301", "Strict-Transport-Security"} {
		if !bytes.Contains([]byte(conf), []byte(want)) {
			t.Fatalf("conf does not carry %q:\n%s", want, conf)
		}
	}
	if row := fx.flags(t, "blog"); row.force != 1 || row.hsts != 1 {
		t.Fatalf("stored flags = %+v, want both on", row)
	}
}

// TestAPISiteCertificateSettingsRequiresAField pins the 422 for a body that
// writes nothing: a version that bumps for a no-op would lie in the history.
func TestAPISiteCertificateSettingsRequiresAField(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)
	oldConf := fx.confFile(t, "blog")
	want := settingsRow{tls: 1, version: 1, rv: 1}

	for name, body := range map[string]any{
		"empty object":  map[string]any{},
		"version only":  map[string]any{"expected_version": 1},
		"unrelated key": map[string]any{"name": "Blog Two"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := fx.putSettings(t, "blog", body, `"site:blog:1"`, "idem-site-cert-settings-none")
			env := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
			if got, _ := env.Details["reason"].(string); got != "settings_required" {
				t.Fatalf("details.reason = %v, want settings_required", env.Details["reason"])
			}
		})
	}
	fx.assertFlagsRefused(t, want, oldConf, 1)
}

// TestAPISiteCertificateSettingsTLSRequired pins the model's rule through this
// route: either switch on a site without TLS is 422 tls_required and changes
// nothing. Clearing a switch is still allowed on such a site, because a false
// needs no certificate.
func TestAPISiteCertificateSettingsTLSRequired(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createBlog(t)
	oldConf := fx.confFile(t, "blog")
	want := settingsRow{version: 1, rv: 1}

	for name, body := range map[string]any{
		"force": map[string]any{"force_https": true},
		"hsts":  map[string]any{"hsts": true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := fx.putSettings(t, "blog", body, `"site:blog:1"`, "idem-site-cert-settings-tls")
			wantAPIError(t, rec, http.StatusUnprocessableEntity, "tls_required")
		})
	}
	fx.assertFlagsRefused(t, want, oldConf, 1)

	rec := fx.putSettings(t, "blog", map[string]any{"force_https": false},
		`"site:blog:1"`, "idem-site-cert-settings-clear")
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if row := fx.flags(t, "blog"); row.force != 0 || row.version != 2 || row.rv != 2 {
		t.Fatalf("stored flags = %+v, want force off at version 2/2", row)
	}
}

// TestAPISiteCertificateSettingsPrecondition pins §7.2 on this path: 428
// without a version, 404 for an unknown site, the body alternative, and 409 for
// a version that moved.
func TestAPISiteCertificateSettingsPrecondition(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)
	oldConf := fx.confFile(t, "blog")
	want := settingsRow{tls: 1, version: 1, rv: 1}

	rec := fx.putSettings(t, "blog", map[string]any{"force_https": true}, "",
		"idem-site-cert-settings-428")
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)
	fx.assertFlagsRefused(t, want, oldConf, 1)

	wantAPIError(t, fx.putSettings(t, "nope", map[string]any{"force_https": true},
		`"site:nope:1"`, "idem-site-cert-settings-404"),
		http.StatusNotFound, "site_not_found")

	// expected_version is §7.2's body alternative to If-Match.
	rec = fx.putSettings(t, "blog",
		map[string]any{"force_https": true, "expected_version": 1},
		"", "idem-site-cert-settings-ev")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected_version status = %d, want 200 (%s)", rec.Code, rec.Body)
	}

	confAfter := fx.confFile(t, "blog")
	rec = fx.putSettings(t, "blog", map[string]any{"hsts": true},
		`"site:blog:1"`, "idem-site-cert-settings-stale")
	env := wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
	if got, _ := env.Details["current_etag"].(string); got != `"site:blog:2"` {
		t.Fatalf("details.current_etag = %v", env.Details["current_etag"])
	}
	if row := fx.flags(t, "blog"); row != (settingsRow{tls: 1, force: 1, version: 2, rv: 2}) {
		t.Fatalf("row after a 409 = %+v, want the committed force_https only", row)
	}
	if now := fx.confFile(t, "blog"); now != confAfter {
		t.Fatalf("conf changed after a 409")
	}
}

// TestAPISiteCertificateSettingsApplyFailure pins the refused-host path: the
// pending version fails, the site row and the file stay as the caller read
// them, and the answer is the apply's 422 rather than a 500.
func TestAPISiteCertificateSettingsApplyFailure(t *testing.T) {
	fx := newSiteCertSettingsFixture(t)
	fx.createTLSBlog(t)
	oldConf := fx.confFile(t, "blog")

	calls := 0
	fx.mgr.run = func(_ context.Context, _ string, _ []string, out io.Writer) error {
		calls++
		fmt.Fprint(out, "nginx: [emerg] test failed\n")
		if calls == 1 {
			return errors.New("exit status 1")
		}
		return nil
	}
	rec := fx.putSettings(t, "blog", map[string]any{"force_https": true},
		`"site:blog:1"`, "idem-site-cert-settings-apply")
	env := wantAPIError(t, rec, http.StatusUnprocessableEntity, "nginx_test_failed")
	if output, _ := env.Details["output"].(string); output == "" {
		t.Fatalf("details.output = %v, want the nginx output", env.Details["output"])
	}
	if restored, _ := env.Details["restored"].(bool); !restored {
		t.Fatalf("details.restored = %v, want true", env.Details["restored"])
	}

	fx.assertFlagsRefused(t, settingsRow{tls: 1, version: 1, rv: 1}, oldConf, 2)
	versions := fx.versionRows(t, "blog")
	if versions[1].status != siterepo.StatusFailed || versions[1].base != 1 ||
		versions[1].tool != apiToolSitesUpdate {
		t.Fatalf("failed version = %+v, want failed/base 1/sites.update", versions[1])
	}
	if n := fx.pendingCount(t, "blog"); n != 0 {
		t.Fatalf("pending versions after a failed apply = %d, want 0", n)
	}
}
