package agentcore

// P3c tests for DELETE /v1/sites/{id}/backups/{backup_id}. The fixture is the
// create's: a real agent database, a real SiteManager whose nginx is /bin/true,
// and archives built by the real POST, so every assertion is about bytes that
// exist and a row that P3c's own create wrote.
//
// The delete is two facts: the row is retired (state=deleted, deleted_at set)
// and the archive is unlinked. The tests that matter are the refusals — an
// unknown id, another site's id and an already retired row are the same 404 —
// and the degradation — a missing archive or one that cannot be unlinked must
// not turn a successful retirement into a 500.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// siteBackupDeleteFixture is the backup fixture plus its DELETE helpers.
type siteBackupDeleteFixture struct {
	*siteBackupFixture
}

func newSiteBackupDeleteFixture(t *testing.T) *siteBackupDeleteFixture {
	t.Helper()
	return &siteBackupDeleteFixture{siteBackupFixture: newSiteBackupFixture(t)}
}

// createBackup builds one real archive through the POST and returns its row, so
// a delete test starts from the same state a panel would.
func (fx *siteBackupDeleteFixture) createBackup(t *testing.T, siteID string) agentapi.SiteBackup {
	t.Helper()
	rec := fx.doBackup(t, siteID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed backup status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	return dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
}

// doDeleteBackup sends one DELETE. body is sent verbatim when non-nil, which is
// what distinguishes "no body" (the panel's own client) from a confirm.
func (fx *siteBackupDeleteFixture) doDeleteBackup(t *testing.T, siteID, backupID string,
	body []byte) *httptest.ResponseRecorder {
	t.Helper()
	path := apiPathSites + "/" + siteID + "/" + siteRouteBackups + "/" + backupID
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	var req *http.Request
	if reader == nil {
		req = httptest.NewRequest(http.MethodDelete, path, nil)
	} else {
		req = httptest.NewRequest(http.MethodDelete, path, reader)
	}
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_backup_delete_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// backupState reads the two columns a retirement changes. deleted stays a
// pointer so "not retired" is nil and a stamp is a number, without importing
// database/sql into a transport test (lint-arch rule 10).
func (fx *siteBackupDeleteFixture) backupState(t *testing.T, id string) (string, *int64) {
	t.Helper()
	var (
		state   string
		deleted *int64
	)
	if err := fx.db.SQL().QueryRow(
		`SELECT state, deleted_at FROM sp_site_backups WHERE id = ?`, id).Scan(
		&state, &deleted); err != nil {
		t.Fatalf("backup state %s: %v", id, err)
	}
	return state, deleted
}

// assertBackupReady is the "nothing was written" assertion of a refusal.
func (fx *siteBackupDeleteFixture) assertBackupReady(t *testing.T, backup agentapi.SiteBackup) {
	t.Helper()
	if state, deleted := fx.backupState(t, backup.ID); state != siterepo.BackupReady ||
		deleted != nil {
		t.Fatalf("backup %s state/deleted = %q/%v, want ready and unstamped",
			backup.ID, state, deleted)
	}
	if _, err := os.Stat(backup.Path); err != nil {
		t.Fatalf("archive %s was removed by a refused delete: %v", backup.Path, err)
	}
}

// TestAPISiteBackupDelete is the happy path twice over: no body is a valid call
// (risk=write needs no confirm) and a matching confirm retires the second one.
func TestAPISiteBackupDelete(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	plain := fx.createBackup(t, "blog")
	confirmed := fx.createBackup(t, "blog")

	for _, tc := range []struct {
		name   string
		backup agentapi.SiteBackup
		body   []byte
	}{
		{"no body", plain, nil},
		{"matching confirm", confirmed, []byte(`{"confirm":"` + confirmed.ID + `"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doDeleteBackup(t, "blog", tc.backup.ID, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
			}
			if out := dataAs[agentapi.SiteBackupDeleteResult](t, envelopeOf(t, rec)); !out.Removed {
				t.Fatalf("removed = %v, want true", out.Removed)
			}
			state, deleted := fx.backupState(t, tc.backup.ID)
			if state != siterepo.BackupDeleted || deleted == nil {
				t.Fatalf("state/deleted = %q/%v, want deleted and stamped", state, deleted)
			}
			if _, err := os.Stat(tc.backup.Path); !os.IsNotExist(err) {
				t.Fatalf("archive %s survived the delete: %v", tc.backup.Path, err)
			}
			// The site itself is untouched: a backup delete never edits a
			// configuration or a row of the site.
			if n := fx.siteCount(t); n != 1 {
				t.Fatalf("site rows = %d, want 1", n)
			}
		})
	}
}

// TestAPISiteBackupDeleteUnknownAndCrossSite covers the 404 that hides other
// sites: an unknown id and a backup of another site answer the same code, and
// the other site's row and archive are untouched.
func TestAPISiteBackupDeleteUnknownAndCrossSite(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	shop := siteCreateBody()
	shop["id"] = "shop"
	shop["name"] = "Shop"
	shop["domains"] = []string{"shop.example.com"}
	if rec := fx.post(t, shop, true, "idem-site-backup-shop"); rec.Code != http.StatusCreated {
		t.Fatalf("seed shop status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	other := fx.createBackup(t, "shop")

	cases := []struct{ name, id string }{
		{"unknown", "bak_nope"},
		{"other site", other.ID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doDeleteBackup(t, "blog", tc.id, nil)
			wantAPIError(t, rec, http.StatusNotFound, "backup_not_found")
			fx.assertBackupReady(t, other)
		})
	}
}

// TestAPISiteBackupDeleteRetiredIs404 keeps a repeated delete honest: the first
// call retires the row, the second answers the same 404 a GET-shaped lookup
// would, and the row keeps the deleted_at of the first call.
func TestAPISiteBackupDeleteRetiredIs404(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	if rec := fx.doDeleteBackup(t, "blog", backup.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	_, first := fx.backupState(t, backup.ID)
	if first == nil {
		t.Fatal("deleted_at is not stamped after the first delete")
	}
	rec := fx.doDeleteBackup(t, "blog", backup.ID, nil)
	wantAPIError(t, rec, http.StatusNotFound, "backup_not_found")
	if _, again := fx.backupState(t, backup.ID); again == nil || *again != *first {
		t.Fatalf("deleted_at = %v, want the first stamp %d", again, *first)
	}
}

// TestAPISiteBackupDeleteConfirmMismatch is §4.7's 422 applied to the optional
// confirm: a present-but-wrong value is a malformed request, and neither the
// row nor the file changes. Invalid JSON is refused the same way.
func TestAPISiteBackupDeleteConfirmMismatch(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")

	for _, tc := range []struct {
		name   string
		body   []byte
		reason string
	}{
		{"wrong id", []byte(`{"confirm":"bak_other"}`), "confirm_mismatch"},
		{"empty confirm", []byte(`{"confirm":""}`), "confirm_mismatch"},
		{"invalid json", []byte(`{"confirm":`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.doDeleteBackup(t, "blog", backup.ID, tc.body)
			err := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
			if got := err.Details["reason"]; tc.reason != "" && got != tc.reason {
				t.Fatalf("details.reason = %v, want %q", got, tc.reason)
			}
			fx.assertBackupReady(t, backup)
		})
	}
}

// TestAPISiteBackupDeleteArchiveMissing is the degradation: an operator who
// pruned state/backups by hand still gets the row retired with 200, because the
// row is the catalogue and the missing file is the expected ENOENT.
func TestAPISiteBackupDeleteArchiveMissing(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	if err := os.Remove(backup.Path); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	rec := fx.doDeleteBackup(t, "blog", backup.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if state, deleted := fx.backupState(t, backup.ID); state != siterepo.BackupDeleted ||
		deleted == nil {
		t.Fatalf("state/deleted = %q/%v, want deleted and stamped", state, deleted)
	}
}

// TestAPISiteBackupDeleteArchiveUnremovable is the other degradation: an
// archive that cannot be unlinked is logged and left behind, and the callback
// still answers 200 because the row it names is retired. A non-empty directory
// in the archive's place is an unlink error that needs no permission tricks
// (the tests may run as root, where chmod proves nothing).
func TestAPISiteBackupDeleteArchiveUnremovable(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	if err := os.Remove(backup.Path); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	if err := os.MkdirAll(backup.Path, 0o755); err != nil {
		t.Fatalf("replace archive with a directory: %v", err)
	}
	if err := os.WriteFile(backup.Path+"/inner", []byte("x"), 0o644); err != nil {
		t.Fatalf("fill directory: %v", err)
	}
	rec := fx.doDeleteBackup(t, "blog", backup.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if state, deleted := fx.backupState(t, backup.ID); state != siterepo.BackupDeleted ||
		deleted == nil {
		t.Fatalf("state/deleted = %q/%v, want deleted and stamped", state, deleted)
	}
	if _, err := os.Stat(backup.Path); err != nil {
		t.Fatalf("the unremovable path vanished, so the test proved nothing: %v", err)
	}
}

// TestAPISiteBackupDeleteUnavailable is the fail-closed gate: a server without
// the agent database has no row to retire, so the request never touches a file.
func TestAPISiteBackupDeleteUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	req := httptest.NewRequest(http.MethodDelete,
		apiPathSites+"/blog/backups/bak_1", nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
}

// TestAPISiteBackupDeleteMethodNotAllowed pins the item route's method set: the
// single-backup read and the DELETE are the only meanings it has.
func TestAPISiteBackupDeleteMethodNotAllowed(t *testing.T) {
	fx := newSiteBackupDeleteFixture(t)
	for _, method := range []string{http.MethodPut, http.MethodPost} {
		rec := apiDo(t, fx.s, method, apiPathSites+"/blog/backups/bak_1",
			apiTestToken, "req_site_backup_delete_405")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405 (%s)", method, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != "GET, HEAD, DELETE" {
			t.Fatalf("%s Allow = %q", method, got)
		}
	}
}
