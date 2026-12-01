package database

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/paths"
)

func adminCtx() context.Context {
	return approval.WithRole(context.Background(), "admin")
}

func (r *recordingSink) first(event string) (audit.Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.events {
		if ev.Event == event {
			return ev, true
		}
	}
	return audit.Event{}, false
}

func seedUnregisterServer(t *testing.T, h *harness, id, engine, mode string) {
	t.Helper()
	ctx := context.Background()
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: id, NodeID: localNodeID, Engine: engine, ManagementMode: mode,
		AuthMode: authModeSecret, AdminSecretRef: serverSecretRef(id),
		State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	path, err := h.module.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	if err := os.WriteFile(path, []byte("mysql://root:secret@tcp(127.0.0.1:3306)/"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
}

func seedCatalog(t *testing.T, h *harness, serverID string, names ...string) []Database {
	t.Helper()
	out := make([]Database, 0, len(names))
	for _, name := range names {
		db, err := h.module.servers.UpsertDatabase(context.Background(), Database{
			ID: serverDatabaseID(serverID, name), ServerID: serverID, Name: name,
		})
		if err != nil {
			t.Fatalf("insert catalog %s: %v", name, err)
		}
		out = append(out, db)
	}
	return out
}

func seedBackupRecords(t *testing.T, h *harness, serverID, database string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		err := h.module.servers.InsertServerBackup(context.Background(), ServerBackup{
			ServerID: serverID, DatabaseName: database,
			BackupName: fmt.Sprintf("backup-%d.sql", i+1),
		})
		if err != nil {
			t.Fatalf("insert backup %d: %v", i, err)
		}
	}
}

func seedSiteBinding(t *testing.T, h *harness, siteID, databaseID string) {
	t.Helper()
	ctx := context.Background()
	if err := h.writer.Exec(ctx, `INSERT INTO sp_sites
			(id, name, domains, root, runtime, listen_port, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
		siteID, "Site "+siteID, "[]", filepath.Join(h.dataDir, "sites", siteID),
		"static", 80, int64(1), int64(1)); err != nil {
		t.Fatalf("insert site: %v", err)
	}
	if err := h.writer.Exec(ctx, `INSERT INTO sp_site_databases
			(site_id, database_id, purpose, created_at) VALUES (?,?,?,?)`,
		siteID, databaseID, "", int64(1)); err != nil {
		t.Fatalf("insert site binding: %v", err)
	}
}

func countRows(t *testing.T, h *harness, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.panelDB.SQL().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func assertSecretExists(t *testing.T, h *harness, id string, want bool) {
	t.Helper()
	path, err := h.module.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	_, err = os.Stat(path)
	if want && err != nil {
		t.Fatalf("admin secret should exist: %v", err)
	}
	if !want && !os.IsNotExist(err) {
		t.Fatalf("admin secret should be gone, stat err = %v", err)
	}
}

func TestUnregisterServerRemovesPanelRecordsOnly(t *testing.T) {
	for _, mode := range []string{managementAdopted, managementReadonly} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			sink := captureAudit(t)
			id := "server-" + mode
			seedUnregisterServer(t, h, id, engineMySQL, mode)
			seedCatalog(t, h, id, "appdb", "reporting")
			seedBackupRecords(t, h, id, "appdb", 3)
			diskFile := filepath.Join(paths.Under(h.dataDir).DatabaseBackups(id),
				"appdb", "backup-1.sql")
			if err := os.MkdirAll(filepath.Dir(diskFile), 0o700); err != nil {
				t.Fatalf("mkdir backup: %v", err)
			}
			if err := os.WriteFile(diskFile, []byte("dump"), 0o600); err != nil {
				t.Fatalf("write backup: %v", err)
			}

			res, err := h.module.UnregisterServer(adminCtx(), id, id)
			if err != nil {
				t.Fatalf("unregister: %v", err)
			}
			if res.Unregistered != id || res.Engine != engineMySQL ||
				res.ManagementMode != mode || res.CatalogDatabases != 2 ||
				res.BackupRecords != 3 || res.BackupFilesRetained != 1 ||
				res.SiteBindings != 0 || !res.SecretRemoved {
				t.Fatalf("result = %+v", res)
			}
			if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "were left in place") {
				t.Fatalf("warnings = %+v", res.Warnings)
			}
			if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 0 {
				t.Fatalf("server rows = %d", n)
			}
			if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 0 {
				t.Fatalf("catalog rows = %d", n)
			}
			if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_server_backups WHERE server_id = ?`, id); n != 0 {
				t.Fatalf("backup rows = %d", n)
			}
			assertSecretExists(t, h, id, false)
			raw, err := os.ReadFile(diskFile)
			if err != nil || string(raw) != "dump" {
				t.Fatalf("retained backup file = %q, %v", raw, err)
			}
			ev, ok := sink.first("database.server_unregister")
			if !ok {
				t.Fatalf("audit events = %+v", sink.events)
			}
			if ev.Extra["catalog_databases"] != 2 || ev.Extra["backup_records"] != 3 ||
				ev.Extra["backup_files_retained"] != 1 || ev.Extra["site_bindings"] != 0 ||
				ev.Extra["management_mode"] != mode {
				t.Fatalf("audit extra = %+v", ev.Extra)
			}
		})
	}
}

func TestUnregisterServerRejectsBadConfirm(t *testing.T) {
	h := newHarness(t)
	id := "confirm-server"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	seedCatalog(t, h, id, "appdb")

	for _, confirm := range []string{"other", id + " "} {
		_, err := h.module.UnregisterServer(adminCtx(), id, confirm)
		if codeOf(err) != CodeConfirmInvalid {
			t.Fatalf("confirm %q: err = %v, code = %s", confirm, err, codeOf(err))
		}
		if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 1 {
			t.Fatalf("confirm %q: server rows = %d", confirm, n)
		}
		if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 1 {
			t.Fatalf("confirm %q: catalog rows = %d", confirm, n)
		}
		assertSecretExists(t, h, id, true)
	}
}

func TestUnregisterServerRejectsUnknownMode(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	id := "hybrid-server"
	seedUnregisterServer(t, h, id, engineMySQL, "hybrid")
	seedCatalog(t, h, id, "appdb")

	_, err := h.module.UnregisterServer(adminCtx(), id, id)
	if codeOf(err) != CodeServerMode {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 1 {
		t.Fatalf("server rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 1 {
		t.Fatalf("catalog rows = %d", n)
	}
	assertSecretExists(t, h, id, true)
	ev, ok := sink.first("database.server_unregister")
	if !ok || ev.Extra["rejected"] != CodeServerMode || ev.Extra["reason"] == "" {
		t.Fatalf("audit = %+v, found = %v", ev, ok)
	}
}

func TestUnregisterServerRejectsInvalidID(t *testing.T) {
	h := newHarness(t)

	_, err := h.module.UnregisterServer(adminCtx(), "Bad ID", "Bad ID")
	if codeOf(err) != CodePathInvalid {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
}

func TestUnregisterServerRejectsManaged(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	id := "managed-server"
	seedUnregisterServer(t, h, id, enginePostgres, managementManaged)
	seedCatalog(t, h, id, "appdb")
	seedBackupRecords(t, h, id, "appdb", 1)

	_, err := h.module.UnregisterServer(adminCtx(), id, id)
	if codeOf(err) != CodeServerManaged {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 1 {
		t.Fatalf("server rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 1 {
		t.Fatalf("catalog rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_server_backups WHERE server_id = ?`, id); n != 1 {
		t.Fatalf("backup rows = %d", n)
	}
	assertSecretExists(t, h, id, true)
	ev, ok := sink.first("database.server_unregister")
	if !ok || ev.Extra["rejected"] != CodeServerManaged || ev.Extra["reason"] == "" {
		t.Fatalf("audit = %+v, found = %v", ev, ok)
	}
}

func TestUnregisterServerRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	id := "admin-server"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	seedCatalog(t, h, id, "appdb")

	req := httptest.NewRequest(http.MethodDelete, "/servers/"+id+"?confirm="+id, nil)
	rec := httptest.NewRecorder()
	h.module.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != CodeAdminRequired {
		t.Fatalf("code = %s", body.Error.Code)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 1 {
		t.Fatalf("server rows = %d", n)
	}
	assertSecretExists(t, h, id, true)
}

func TestUnregisterServerUnknownID(t *testing.T) {
	h := newHarness(t)
	_, err := h.module.UnregisterServer(adminCtx(), "missing-server", "missing-server")
	if codeOf(err) != CodeServerNotFound {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
}

func TestUnregisterServerRejectsSiteBinding(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	id := "bound-server"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	dbs := seedCatalog(t, h, id, "appdb")
	seedSiteBinding(t, h, "site1", dbs[0].ID)

	_, err := h.module.UnregisterServer(adminCtx(), id, id)
	if codeOf(err) != CodeServerBound {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 1 {
		t.Fatalf("server rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 1 {
		t.Fatalf("catalog rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_site_databases WHERE site_id = ?`, "site1"); n != 1 {
		t.Fatalf("binding rows = %d", n)
	}
	assertSecretExists(t, h, id, true)
	ev, ok := sink.first("database.server_unregister")
	if !ok || ev.Extra["rejected"] != CodeServerBound || ev.Extra["site_bindings"] != 1 {
		t.Fatalf("audit = %+v, found = %v", ev, ok)
	}
}

func TestUnregisterServerSecretCleanupFailureIsObservable(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	id := "secret-failure"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	seedCatalog(t, h, id, "appdb")
	path, err := h.module.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove secret file: %v", err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("make secret directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write keeper: %v", err)
	}

	_, err = h.module.UnregisterServer(adminCtx(), id, id)
	if codeOf(err) != CodeSecretCleanup {
		t.Fatalf("err = %v, code = %s", err, codeOf(err))
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_database_servers WHERE id = ?`, id); n != 0 {
		t.Fatalf("server rows = %d", n)
	}
	if n := countRows(t, h, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, id); n != 0 {
		t.Fatalf("catalog rows = %d", n)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("secret path should still exist: %v", statErr)
	}
	if _, ok := sink.first("database.server_unregister_secret_cleanup_failed"); !ok {
		t.Fatalf("audit events = %+v", sink.events)
	}
}
