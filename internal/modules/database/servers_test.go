package database

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

func TestListServersAutoRegistersInstalledApps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket discovery is not supported on Windows")
	}
	runDir := localRunDir(t)
	listenSocket(t, filepath.Join(runDir, "mariadb", "mysqld.sock"))
	if err := os.MkdirAll(filepath.Join(runDir, "postgresql"), 0o755); err != nil {
		t.Fatalf("mkdir postgres socket dir: %v", err)
	}
	h := newHarness(t)
	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		return []InstalledApp{
			{ID: "mariadb", Capabilities: []string{"mysql"}},
			{ID: "postgresql", Capabilities: []string{"postgresql"}},
		}, nil
	})

	admin := approval.WithRole(context.Background(), "admin")
	res, err := h.module.ListServers(admin)
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("servers = %+v", res.Servers)
	}
	byID := map[string]Server{}
	for _, srv := range res.Servers {
		byID[srv.ID] = srv
	}
	mysql := byID["mariadb"]
	if mysql.Engine != engineMySQL || mysql.ManagementMode != managementManaged ||
		mysql.AppID != "mariadb" || mysql.AuthMode != authModeSocket ||
		mysql.HasAdminSecret {
		t.Fatalf("mariadb server = %+v", mysql)
	}
	pg := byID["postgresql"]
	if pg.Engine != enginePostgres || pg.ManagementMode != managementManaged ||
		pg.Listen != filepath.Join(runDir, "postgresql") ||
		pg.AuthMode != authModeSocket {
		t.Fatalf("postgres server = %+v", pg)
	}
	for _, id := range []string{"mariadb", "postgresql"} {
		if _, err := h.module.readServerAdminSecret(id); codeOf(err) != CodeSecretMissing {
			t.Fatalf("%s has an admin secret: %v", id, err)
		}
	}
	again, err := h.module.ListServers(admin)
	if err != nil {
		t.Fatalf("list servers again: %v", err)
	}
	if again.Count != 2 {
		t.Fatalf("duplicate servers = %+v", again.Servers)
	}
}

func TestListServersRequiresAdminBeforeDiscovery(t *testing.T) {
	h := newHarness(t)
	calls := 0
	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		calls++
		return nil, nil
	})
	_, err := h.module.ListServers(context.Background())
	if codeOf(err) != CodeAdminRequired {
		t.Fatalf("list servers code = %s (%v)", codeOf(err), err)
	}
	if calls != 0 {
		t.Fatalf("local app discovery ran before the admin gate: %d calls", calls)
	}
}

func localMysqlApps(installed bool) LocalAppsFunc {
	return func(context.Context) ([]InstalledApp, error) {
		if !installed {
			return nil, nil
		}
		return []InstalledApp{{ID: "mariadb", Capabilities: []string{"mysql"}}}, nil
	}
}

func listedServer(t *testing.T, h *harness, apps LocalAppsFunc, id string) Server {
	t.Helper()
	h.module.deps.LocalApps = apps
	if _, err := h.module.ListServers(approval.WithRole(context.Background(), "admin")); err != nil {
		t.Fatalf("list servers: %v", err)
	}
	srv, err := h.module.servers.GetServer(context.Background(), id)
	if err != nil {
		t.Fatalf("get server %s: %v", id, err)
	}
	return srv
}

// TestManagedServerFollowsUninstallAndReinstall pins the row's lifecycle across
// an app uninstall that keeps the data directory. The row is not deleted - the
// reinstall will reuse its socket and app id - but it must stop claiming
// "running" while the package is gone, and flip back on rediscovery.
func TestManagedServerFollowsUninstallAndReinstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket discovery is not supported on Windows")
	}
	runDir := localRunDir(t)
	listenSocket(t, filepath.Join(runDir, "mariadb", "mysqld.sock"))
	h := newHarness(t)
	// An adopted row with the same engine must never be touched by the sweep.
	if err := h.module.servers.UpsertServer(context.Background(), Server{
		ID: "external", NodeID: localNodeID, Engine: engineMySQL, Listen: "127.0.0.1:3306",
		ManagementMode: managementAdopted, AuthMode: authModeSecret, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert adopted server: %v", err)
	}
	if got := listedServer(t, h, localMysqlApps(true), "mariadb"); got.State != serverStateRunning {
		t.Fatalf("installed state = %q, want running", got.State)
	}
	// Uninstalled: no app row, but /run may still hold a stale socket. The row
	// stays (data and app id are what the reinstall reuses) and is degraded.
	got := listedServer(t, h, localMysqlApps(false), "mariadb")
	if got.State != serverStateDegraded {
		t.Fatalf("uninstalled state = %q, want degraded", got.State)
	}
	if got.AuthMode != authModeSocket || got.AppID != "mariadb" {
		t.Fatalf("uninstall rewrote the row: %+v", got)
	}
	if ext := listedServer(t, h, localMysqlApps(false), "external"); ext.State != serverStateRunning {
		t.Fatalf("adopted row was demoted: %+v", ext)
	}
	// Reinstalled: discovery runs again and the same row is running.
	if got := listedServer(t, h, localMysqlApps(true), "mariadb"); got.State != serverStateRunning {
		t.Fatalf("reinstalled state = %q, want running", got.State)
	}
}

func registerProvider(engine string) localProvider {
	want, _ := localEngineFor(engine)
	return localProvider{AppID: "mariadb", localEngine: want}
}

func serverSecretFileExists(t *testing.T, h *harness, id string) bool {
	t.Helper()
	path, err := h.module.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	_, err = os.Stat(path)
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}
	t.Fatalf("stat secret: %v", err)
	return false
}

func TestRegisterLocalProviderKeepsSecretWhenUpsertFails(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	ref, err := h.module.ensureServerAdminSecret("mariadb", "root@unix(/run/old)/mysql")
	if err != nil {
		t.Fatalf("stage secret: %v", err)
	}
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/old/mysqld.sock",
		ManagementMode: managementManaged, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	if _, err := h.panelDB.SQL().ExecContext(ctx, `CREATE TRIGGER fail_server_update
		BEFORE UPDATE ON sp_database_servers
		BEGIN SELECT RAISE(ABORT, 'upsert blocked'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := h.module.registerLocalProvider(ctx, registerProvider(engineMySQL)); err == nil {
		t.Fatal("register succeeded although the server row could not be updated")
	}
	if !serverSecretFileExists(t, h, "mariadb") {
		t.Fatal("failed upsert removed the old secret")
	}
	got, err := h.module.servers.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if got.AuthMode != authModeSecret || !got.HasAdminSecret {
		t.Fatalf("server after failed upsert = %+v", got)
	}
}

func TestRegisterLocalProviderSkipsNonManagedServers(t *testing.T) {
	for _, mode := range []string{managementAdopted, managementReadonly} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			ctx := context.Background()
			ref, err := h.module.ensureServerAdminSecret("mariadb", "adopted-admin-dsn")
			if err != nil {
				t.Fatalf("stage secret: %v", err)
			}
			if err := h.module.servers.UpsertServer(ctx, Server{
				ID: "mariadb", Engine: engineMySQL, Listen: "/run/old/mysqld.sock",
				ManagementMode: mode, AuthMode: authModeSecret,
				AdminSecretRef: ref, State: serverStateRunning,
			}); err != nil {
				t.Fatalf("insert server: %v", err)
			}
			sink := captureAudit(t)
			h.module.deps.Logger = nil
			if err := h.module.registerLocalProvider(ctx, registerProvider(engineMySQL)); err != nil {
				t.Fatalf("register: %v", err)
			}
			got, err := h.module.servers.GetServer(ctx, "mariadb")
			if err != nil {
				t.Fatalf("get server: %v", err)
			}
			if got.ManagementMode != mode || got.AuthMode != authModeSecret ||
				got.Listen != "/run/old/mysqld.sock" || !got.HasAdminSecret {
				t.Fatalf("non-managed server was overwritten: %+v", got)
			}
			if !serverSecretFileExists(t, h, "mariadb") {
				t.Fatal("skip removed the secret")
			}
			if !sink.has("database.server_auto_register_skipped") {
				t.Fatalf("audit events = %+v", sink.events)
			}
			if sink.has("database.server_auto_register") {
				t.Fatalf("skipped server was audited as registered: %+v", sink.events)
			}
		})
	}
}

func TestRegisterLocalProviderUpgradesManagedServer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	localRunDir(t)
	ref, err := h.module.ensureServerAdminSecret("mariadb", "root@unix(/run/old)/mysql")
	if err != nil {
		t.Fatalf("stage secret: %v", err)
	}
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/old/mysqld.sock",
		ManagementMode: managementManaged, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	if err := h.module.registerLocalProvider(ctx, registerProvider(engineMySQL)); err != nil {
		t.Fatalf("register: %v", err)
	}
	got, err := h.module.servers.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if got.AuthMode != authModeSocket || got.HasAdminSecret {
		t.Fatalf("managed server not upgraded: %+v", got)
	}
	if serverSecretFileExists(t, h, "mariadb") {
		t.Fatal("old secret survived the upgrade")
	}
}

// TestLocalManagedDSNBuildsPanelSocketCredential pins the package contract: the
// panel connects as the database's own saopanel account, without a password,
// through a socket under the run directory.
func TestLocalManagedDSNBuildsPanelSocketCredential(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket DSN parsing is not supported on Windows")
	}
	runDir := localRunDir(t)
	mysqlSocket := filepath.Join(runDir, "mariadb", "mysqld.sock")
	mysqlSrv := Server{Engine: engineMySQL, Listen: mysqlSocket, AuthMode: authModeSocket}
	got, err := localManagedDSN(mysqlSrv)
	if err != nil {
		t.Fatalf("mysql dsn: %v", err)
	}
	want := "mysql://saopanel@unix(" + mysqlSocket + ")/mysql"
	if got != want {
		t.Fatalf("mysql dsn = %q, want %q", got, want)
	}
	if _, err := parseAdminDSN(engineMySQL, got); err != nil {
		t.Fatalf("parse mysql dsn: %v", err)
	}

	pgDir := filepath.Join(runDir, "postgresql")
	pgSrv := Server{Engine: enginePostgres, Listen: pgDir, AuthMode: authModeSocket}
	got, err = localManagedDSN(pgSrv)
	if err != nil {
		t.Fatalf("postgres dsn: %v", err)
	}
	if !strings.HasPrefix(got, "postgres://saopanel@/postgres?host=") {
		t.Fatalf("postgres dsn = %q", got)
	}
	if _, err := parseAdminDSN(enginePostgres, got); err != nil {
		t.Fatalf("parse postgres dsn: %v", err)
	}
}

func TestCreateServerDatabaseIsDirectForAdmin(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/mariadb.sock",
		ManagementMode: managementManaged, AppID: "mariadb", State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	in := CreateServerDatabaseInput{Name: "appdb", Confirm: "appdb"}
	if _, err := h.module.CreateServerDatabase(ctx, "mariadb", in); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous create code = %s (%v)", codeOf(err), err)
	}
	admin := approval.WithRole(context.Background(), "admin")
	in.Confirm = "other"
	if _, err := h.module.CreateServerDatabase(admin, "mariadb", in); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("confirm code = %s (%v)", codeOf(err), err)
	}
	in.Confirm = "appdb"
	_, err := h.module.CreateServerDatabase(admin, "mariadb", in)
	if codeOf(err) != CodeSecretMissing {
		t.Fatalf("create without local admin secret code = %s (%v)", codeOf(err), err)
	}
}

func TestServerDatabasesFallsBackToRecordedCatalog(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/mariadb.sock",
		ManagementMode: managementManaged, AppID: "mariadb", State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("mariadb", "appdb"), ServerID: "mariadb", Name: "appdb",
	}); err != nil {
		t.Fatalf("insert database: %v", err)
	}
	res, err := h.module.ServerDatabases(approval.WithRole(ctx, "admin"), "mariadb")
	if err != nil {
		t.Fatalf("server databases: %v", err)
	}
	if !res.Stale || len(res.Databases) != 1 || res.Databases[0].Name != "appdb" {
		t.Fatalf("server databases = %+v", res)
	}
}

func TestNormalizeServerCharset(t *testing.T) {
	if got, err := normalizeServerCharset(engineMySQL, ""); err != nil || got != "utf8mb4" {
		t.Fatalf("mysql default = %q, %v", got, err)
	}
	if got, err := normalizeServerCharset(enginePostgres, "utf8"); err != nil || got != "UTF8" {
		t.Fatalf("postgres utf8 = %q, %v", got, err)
	}
	if _, err := normalizeServerCharset(engineMySQL, "latin1"); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("mysql charset code = %s", codeOf(err))
	}
}
