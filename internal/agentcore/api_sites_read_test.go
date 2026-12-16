package agentcore

// P3a tests for the child reads: versions, certificate, backups and trash. The
// fixture rows live in api_sites_read_fixture_test.go; the assertions here are
// about the contract: order, ETag/304, 404 codes, the limit bound and the field
// mapping (conf only on a single version, NULL columns omitted).

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/agentapi"
)

func TestAPISiteVersionsList(t *testing.T) {
	fx := newSiteReadFixture(t)
	rec := siteReadGET(t, fx, apiPathSites+"/alpha/versions")
	// The list is a history page: conf would be megabytes of nginx config.
	if strings.Contains(rec.Body.String(), `"conf"`) {
		t.Fatalf("version list returned conf: %s", rec.Body)
	}
	list := dataAs[agentapi.SiteVersionList](t, envelopeOf(t, rec))
	if list.HasMore {
		t.Error("has_more = true with three rows and the default limit")
	}
	// current is the parent site's configuration version (sp_sites.version),
	// not the newest row in the page: alpha's row says 3.
	if list.Current != 3 {
		t.Fatalf("current = %d, want the site's configuration version 3", list.Current)
	}
	// The list's parent gate is the same 404 as every other child read.
	assertSiteNotFound(t, fx, apiPathSites+"/nope/versions", "site_not_found")
	versions := make([]int, 0, len(list.Items))
	for _, item := range list.Items {
		versions = append(versions, item.Version)
	}
	if fmt.Sprint(versions) != "[3 2 1]" {
		t.Fatalf("versions = %v, want newest first", versions)
	}

	pending := list.Items[0]
	if pending.Status != "pending" || pending.ETag != `"sitever:alpha:3"` {
		t.Errorf("pending = %+v", pending)
	}
	if pending.CommittedAt != nil {
		t.Errorf("pending committed_at = %v, want omitted", pending.CommittedAt)
	}
	if pending.ApprovalID != "appr_3" || pending.Note != "" {
		t.Errorf("pending approval/note = %q/%q", pending.ApprovalID, pending.Note)
	}

	first := list.Items[2]
	if first.SHA256 != "sha256:v1" || first.BaseVersion != 0 || first.Actor != "local-admin" {
		t.Errorf("v1 hashes = %+v", first)
	}
	if first.Conf != "" || first.Note != "first import" {
		t.Errorf("v1 conf/note = %q/%q, want empty conf", first.Conf, first.Note)
	}
	if first.CommittedAt == nil || !first.CommittedAt.Equal(siteTestCreated.Add(time.Minute)) {
		t.Errorf("v1 committed_at = %v", first.CommittedAt)
	}
	if !first.CreatedAt.Equal(siteTestCreated.Add(time.Hour)) {
		t.Errorf("v1 created_at = %v", first.CreatedAt)
	}
}

func TestAPISiteVersionsLimit(t *testing.T) {
	fx := newSiteReadFixture(t)
	for _, tc := range []struct {
		query string
		want  int
		more  bool
	}{
		{"?limit=2", 2, true},
		{"?limit=1", 1, true},
		{"?limit=999", 3, false},
		{"?limit=abc", 3, false},
		{"?limit=0", 3, false},
	} {
		list := dataAs[agentapi.SiteVersionList](t,
			envelopeOf(t, siteReadGET(t, fx, apiPathSites+"/alpha/versions"+tc.query)))
		if len(list.Items) != tc.want || list.HasMore != tc.more {
			t.Fatalf("%s: %d items has_more=%v, want %d/%v",
				tc.query, len(list.Items), list.HasMore, tc.want, tc.more)
		}
		if list.Items[0].Version != 3 {
			t.Fatalf("%s: first version = %d, want 3", tc.query, list.Items[0].Version)
		}
	}
}

func TestAPISiteVersionGet(t *testing.T) {
	fx := newSiteReadFixture(t)
	path := apiPathSites + "/alpha/versions/1"
	rec := siteReadGET(t, fx, path)
	version := dataAs[agentapi.SiteVersion](t, envelopeOf(t, rec))
	if version.Conf != "server { listen 80; }" || version.ETag != `"sitever:alpha:1"` {
		t.Fatalf("version = %+v", version)
	}
	if got := rec.Header().Get("ETag"); got != version.ETag {
		t.Fatalf("ETag header = %q, body etag = %q", got, version.ETag)
	}
	notModified := apiDoWithHeader(t, fx.s, path, version.ETag)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("304 = %d body %q", notModified.Code, notModified.Body)
	}
	assertSiteNotFound(t, fx, apiPathSites+"/alpha/versions/99", "version_not_found")
	assertSiteNotFound(t, fx, apiPathSites+"/alpha/versions/x", "version_not_found")
	assertSiteNotFound(t, fx, apiPathSites+"/nope/versions/1", "site_not_found")
}

func TestAPISiteCertificate(t *testing.T) {
	fx := newSiteReadFixture(t)
	path := apiPathSites + "/alpha/certificates"
	rec := siteReadGET(t, fx, path)
	cert := dataAs[agentapi.SiteCertificate](t, envelopeOf(t, rec))
	if cert.PrimaryDomain != "a.example.com" || cert.Status != "issued" {
		t.Fatalf("cert = %+v", cert)
	}
	if len(cert.Domains) != 2 || cert.Serial != "0A1B" || cert.FingerprintSHA256 != "sha256:fp" {
		t.Errorf("cert identity = %+v", cert)
	}
	if cert.NotBefore == nil || cert.NotAfter == nil || cert.IssuedAt == nil {
		t.Errorf("cert windows = %+v", cert)
	}
	if cert.RenewedAt != nil || cert.LastError != "" {
		t.Errorf("cert optional fields = %v / %q", cert.RenewedAt, cert.LastError)
	}
	wantETag := fmt.Sprintf("\"sitecert:alpha:%d\"", ms(siteTestCreated.Add(5*time.Hour)))
	if cert.ETag != wantETag || rec.Header().Get("ETag") != wantETag {
		t.Fatalf("cert etag = %q header %q, want %q", cert.ETag, rec.Header().Get("ETag"), wantETag)
	}
	if notModified := apiDoWithHeader(t, fx.s, path, wantETag); notModified.Code != http.StatusNotModified {
		t.Fatalf("304 status = %d", notModified.Code)
	}

	// A pending certificate carries last_error and omits the never-set fields.
	body := siteReadGET(t, fx, apiPathSites+"/beta/certificates").Body.String()
	if strings.Contains(body, `"serial"`) || !strings.Contains(body, `"last_error":"dns: NXDOMAIN"`) {
		t.Fatalf("beta certificate body = %s", body)
	}
	assertSiteNotFound(t, fx, apiPathSites+"/gamma/certificates", "certificate_not_found")
	assertSiteNotFound(t, fx, apiPathSites+"/nope/certificates", "site_not_found")
}

func TestAPISiteBackupsList(t *testing.T) {
	fx := newSiteReadFixture(t)
	list := dataAs[agentapi.SiteBackupList](t,
		envelopeOf(t, siteReadGET(t, fx, apiPathSites+"/alpha/backups")))
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	if fmt.Sprint(ids) != "[bak_a3 bak_a2 bak_a1]" {
		t.Fatalf("backup ids = %v, want newest first", ids)
	}
	ready := list.Items[2]
	if ready.State != "ready" || ready.SizeBytes != 4096 || !ready.DBIncluded {
		t.Errorf("ready backup = %+v", ready)
	}
	if ready.SHA256 != "sha256:bak1" || ready.ConfigSHA256 != "sha256:cfg1" ||
		ready.FilesSHA256 != "sha256:files1" || ready.FilesCount != 12 {
		t.Errorf("ready hashes = %+v", ready)
	}
	if ready.FinishedAt == nil || ready.DeletedAt != nil || ready.Actor != "local-admin" {
		t.Errorf("ready lifecycle = %+v", ready)
	}
	if want := fmt.Sprintf("\"sitebak:bak_a1:ready:%d\"", ms(siteTestCreated.Add(time.Hour))); ready.ETag != want {
		t.Errorf("ready etag = %q, want %q", ready.ETag, want)
	}
	deleted := list.Items[0]
	if deleted.State != "deleted" || deleted.DeletedAt == nil || deleted.Message != "" {
		t.Errorf("deleted backup = %+v", deleted)
	}

	// The list is scoped to one site: beta's single row must not appear.
	beta := dataAs[agentapi.SiteBackupList](t,
		envelopeOf(t, siteReadGET(t, fx, apiPathSites+"/beta/backups")))
	if len(beta.Items) != 1 || beta.Items[0].ID != "bak_b1" {
		t.Fatalf("beta backups = %+v", beta.Items)
	}
}

func TestAPISiteBackupGet(t *testing.T) {
	fx := newSiteReadFixture(t)
	path := apiPathSites + "/alpha/backups/bak_a1"
	rec := siteReadGET(t, fx, path)
	backup := dataAs[agentapi.SiteBackup](t, envelopeOf(t, rec))
	if backup.ID != "bak_a1" || backup.ETag != rec.Header().Get("ETag") {
		t.Fatalf("backup = %+v header %q", backup, rec.Header().Get("ETag"))
	}
	if notModified := apiDoWithHeader(t, fx.s, path, backup.ETag); notModified.Code != http.StatusNotModified {
		t.Fatalf("304 status = %d", notModified.Code)
	}
	// bak_b1 exists, but not under alpha: a scoped lookup must not find it.
	assertSiteNotFound(t, fx, apiPathSites+"/alpha/backups/bak_none", "backup_not_found")
	assertSiteNotFound(t, fx, apiPathSites+"/alpha/backups/bak_b1", "backup_not_found")
	assertSiteNotFound(t, fx, apiPathSites+"/nope/backups/bak_a1", "site_not_found")
}

func TestAPISiteTrashList(t *testing.T) {
	fx := newSiteReadFixture(t)
	list := dataAs[agentapi.SiteTrashList](t,
		envelopeOf(t, siteReadGET(t, fx, apiPathSitesTrash)))
	if len(list.Items) != 2 || list.Items[0].ID != "trash_2" || list.Items[1].ID != "trash_1" {
		t.Fatalf("trash = %+v, want newest-deleted first", list.Items)
	}
	pending := list.Items[0]
	if pending.RestoredAt == nil || pending.Actor != "" || pending.Tool != "" || pending.Note != "" {
		t.Errorf("restored trash = %+v", pending)
	}
	if pending.Version != 5 || pending.ETag != `"trash:trash_2:5"` {
		t.Errorf("restored etag = %q version %d", pending.ETag, pending.Version)
	}
	live := list.Items[1]
	if live.SiteJSON != `{"id":"blog","resource_version":3}` || live.Conf != "server { #blog }" {
		t.Errorf("trash snapshot = %q / %q", live.SiteJSON, live.Conf)
	}
	if live.Actor != "local-admin" || live.Tool != "sites.delete" || live.Note != "oops" {
		t.Errorf("trash provenance = %+v", live)
	}
	if live.RestoredAt != nil || live.ExpiresAt.IsZero() || live.SHA256 != "sha256:trash1" {
		t.Errorf("trash lifecycle = %+v", live)
	}
}

// A site whose id is "trash" must not shadow the collection route: the literal
// path wins, and /v1/sites/trash is the trash list.
func TestAPISiteTrashRouteWinsOverSiteID(t *testing.T) {
	fx := newSiteReadFixture(t)
	fx.insert(t, agentapi.Site{
		ID: "trash", Name: "Trap", Domains: []string{}, Root: "/www/trash",
		Runtime: "static", Listen: 80, ConfigVersion: 1, Version: 1,
		Template: "static", TemplateVersion: 1, Category: "默认分类",
		CreatedAt: siteTestCreated, UpdatedAt: siteTestCreated,
	})
	body := siteReadGET(t, fx, apiPathSitesTrash).Body.String()
	if !strings.Contains(body, `"site_json"`) || strings.Contains(body, `"domains"`) {
		t.Fatalf("/v1/sites/trash answered the site, not the trash list: %s", body)
	}
}

func TestAPISiteReadUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, path := range siteReadPaths {
		rec := apiDo(t, s, http.MethodGet, path, apiTestToken, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", path, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "sites_unavailable" {
			t.Fatalf("%s envelope = %+v", path, env)
		}
	}
}

func TestAPISiteReadMethodNotAllowed(t *testing.T) {
	fx := newSiteReadFixture(t)
	// The certificate path stopped being read-only in P3c: POST issues or
	// renews (site_certificate_issue_test.go) and DELETE forgets the metadata
	// row (site_certificate_write_test.go), so the shared route's Allow list
	// names both. A read-only child still advertises GET alone.
	certPath := apiPathSites + "/alpha/certificates"
	// The two collection POSTs — backup create and certificate issue — are
	// real write routes now. This fixture has no SiteManager, so their write
	// gate answers 503 rather than 405 and only the other methods belong to
	// the read-only table.
	backupsPath := apiPathSites + "/alpha/backups"
	postWritePaths := map[string]bool{certPath: true, backupsPath: true}
	// The single backup stopped being read-only in P3c too: DELETE retires the
	// row and its archive (site_backup_delete_test.go), and the shared route's
	// Allow list names it. The item write needs only the agent database, which
	// this fixture has, so the DELETE is a real retirement rather than a gate
	// answer and is not part of the read-only table either.
	backupItemPath := apiPathSites + "/alpha/backups/bak_a1"
	for _, path := range siteReadPaths {
		wantAllow := http.MethodGet
		switch path {
		case certPath:
			wantAllow = "GET, HEAD, POST, DELETE"
		case backupItemPath:
			wantAllow = "GET, HEAD, DELETE"
		case backupsPath:
			wantAllow = "GET, HEAD, POST"
		}
		if postWritePaths[path] {
			rec := apiDo(t, fx.s, http.MethodPost, path, apiTestToken, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s POST status = %d, want 503", path, rec.Code)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "sites_unavailable" {
				t.Fatalf("%s POST envelope = %+v", path, env)
			}
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			if method == http.MethodDelete && (path == certPath || path == backupItemPath) {
				continue
			}
			if method == http.MethodPost && postWritePaths[path] {
				continue
			}
			rec := apiDo(t, fx.s, method, path, apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d, want 405", method, path, rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != wantAllow {
				t.Fatalf("%s %s Allow = %q, want %q", method, path, got, wantAllow)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
				t.Fatalf("%s %s envelope = %+v", method, path, env)
			}
		}
	}
}

// A deeper path than any route is a 404 on this surface, not a fall-through
// that would read the site id as a filesystem path.
func TestAPISiteReadDeepPathNotFound(t *testing.T) {
	fx := newSiteReadFixture(t)
	for _, path := range []string{
		// /alpha/versions/1/restore and /alpha/backups/bak_a1/restore are
		// real POST routes since P3b-5 and P3c; one segment deeper is still
		// outside every route on this surface.
		apiPathSites + "/alpha/versions/1/restore/extra",
		apiPathSites + "/alpha/backups/bak_a1/restore/extra",
		apiPathSites + "/alpha/widgets",
		// /v1/sites/trash/{id}/restore is a real POST route since P3b-6; one
		// segment deeper is still outside every route on this surface.
		apiPathSitesTrash + "/trash_1/restore/extra",
		apiPathSites + "/alpha/",
	} {
		assertSiteNotFound(t, fx, path, "not_found")
	}
}
