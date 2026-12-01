package database

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/jobs"
)

func TestServerBackupDownload(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	srv := newAdminServer(t, h)

	resp, err := http.Get(srv.URL + "/servers/mariadb/databases/appdb/backups/backup-test/download")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "select 1;\n" {
		t.Fatalf("download status = %d, body = %q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Disposition"); !strings.Contains(got, "attachment") ||
		!strings.Contains(got, "backup-test") {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestServerBackupDownloadRefusals(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	ctx := adminBackupContext()
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")

	for _, name := range []string{"../escape", "..", "a/b", `a\b`, "backup.tmp", "/etc/passwd"} {
		assertBackupDownloadRefused(t, h, name, http.StatusUnprocessableEntity, CodeBackupInvalid)
	}

	if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
		ServerID: "mariadb", DatabaseName: "appdb", BackupName: "backup-missing",
		State: serverBackupStateReady,
	}); err != nil {
		t.Fatal(err)
	}
	assertBackupDownloadRefused(t, h, "backup-missing", http.StatusNotFound, "")

	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-empty", "")
	assertBackupDownloadRefused(t, h, "backup-empty", http.StatusUnprocessableEntity, "")

	dir, err := h.module.serverBackupDir("mariadb", "appdb")
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureServerBackupDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "backup-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
		ServerID: "mariadb", DatabaseName: "appdb", BackupName: "backup-dir",
		State: serverBackupStateReady,
	}); err != nil {
		t.Fatal(err)
	}
	assertBackupDownloadRefused(t, h, "backup-dir", http.StatusUnprocessableEntity, "")

	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-queued", "select 1;\n")
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusQueued}
	if err := h.module.servers.SetServerBackupState(ctx, "mariadb", "appdb",
		"backup-queued", serverBackupStateQueued, int64(len("select 1;\n")), ""); err != nil {
		t.Fatal(err)
	}
	assertBackupDownloadRefused(t, h, "backup-queued", http.StatusUnprocessableEntity, "")
}

func assertBackupDownloadRefused(t *testing.T, h *harness, name string, status int, code string) {
	t.Helper()
	rec := serverBackupDownloadRequest(h, "mariadb", "appdb", name)
	if rec.Code != status {
		t.Fatalf("download %q status = %d, body = %s", name, rec.Code, rec.Body.String())
	}
	if code == "" {
		return
	}
	var failure apiErrorBody
	if err := json.NewDecoder(rec.Body).Decode(&failure); err != nil {
		t.Fatalf("download %q decode: %v", name, err)
	}
	if failure.Error.Code != code {
		t.Fatalf("download %q code = %s, want %s", name, failure.Error.Code, code)
	}
}

func TestServerBackupHTTP(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusQueued}
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	srv := newAdminServer(t, h)
	defer srv.Close()

	assertBackupListHTTP(t, srv)
	for _, tc := range []struct {
		method, path, body, code string
		status                   int
	}{
		{http.MethodGet, "/servers/mariadb/databases/mysql/backups", "", CodeCatalogInvalid, http.StatusUnprocessableEntity},
		{http.MethodDelete, "/servers/mariadb/databases/appdb/backups/backup-test",
			`{"confirm":"other"}`, CodeConfirmInvalid, http.StatusUnprocessableEntity},
		{http.MethodPost, "/servers/mariadb/databases/appdb/backups/backup-test/restore",
			`{"confirm":"other"}`, CodeConfirmInvalid, http.StatusUnprocessableEntity},
	} {
		assertBackupHTTPFailure(t, srv.Config.Handler, tc.method, tc.path, tc.body, tc.status, tc.code)
	}

	assertCreateBackupHTTP(t, srv.Config.Handler)
	assertAnonymousBackupRoutes(t, h.module.HTTP())
}

func assertBackupListHTTP(t *testing.T, srv *httptest.Server) {
	t.Helper()
	resp, err := http.Get(srv.URL + "/servers/mariadb/databases/appdb/backups")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list ServerBackupList
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || len(list.Backups) != 1 ||
		list.Backups[0].BackupName != "backup-test" {
		t.Fatalf("list status = %d, body = %+v", resp.StatusCode, list)
	}
}

func assertCreateBackupHTTP(t *testing.T, handler http.Handler) {
	t.Helper()
	rec := serveBackupRequest(handler, http.MethodPost,
		"/servers/mariadb/databases/appdb/backups", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Job    jobs.Job     `json:"job"`
		Backup ServerBackup `json:"backup"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("create decode: %v", err)
	}
	if created.Job.ID == "" || created.Backup.BackupName == "" {
		t.Fatalf("create response = %+v", created)
	}
}

func assertAnonymousBackupRoutes(t *testing.T, handler http.Handler) {
	t.Helper()
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/servers/mariadb/databases/appdb/backups", ""},
		{http.MethodPost, "/servers/mariadb/databases/appdb/backups", "{}"},
		{http.MethodDelete, "/servers/mariadb/databases/appdb/backups/backup-test", `{"confirm":"backup-test"}`},
		{http.MethodPost, "/servers/mariadb/databases/appdb/backups/backup-test/restore", `{"confirm":"appdb"}`},
		{http.MethodGet, "/servers/mariadb/databases/appdb/backups/backup-test/download", ""},
	} {
		assertBackupHTTPFailure(t, handler, tc.method, tc.path, tc.body,
			http.StatusForbidden, CodeAdminRequired)
	}
}

func assertBackupHTTPFailure(t *testing.T, handler http.Handler, method, path, body string, status int, code string) {
	t.Helper()
	rec := serveBackupRequest(handler, method, path, body)
	if rec.Code != status {
		t.Fatalf("%s %s status = %d, body = %s", method, path, rec.Code, rec.Body.String())
	}
	var failure apiErrorBody
	if err := json.NewDecoder(rec.Body).Decode(&failure); err != nil {
		t.Fatalf("%s %s decode: %v", method, path, err)
	}
	if failure.Error.Code != code {
		t.Fatalf("%s %s code = %s, want %s", method, path, failure.Error.Code, code)
	}
}

func serveBackupRequest(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
