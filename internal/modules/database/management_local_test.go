package database

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	mysql "github.com/go-sql-driver/mysql"

	"saopanel/internal/core/approval"
)

// The packaged server is identified by the capability its manifest provides,
// the same field the store's own preflight reads.
func TestLocalProviderForFindsPackagedApp(t *testing.T) {
	mariadb := []InstalledApp{{ID: "mariadb", Capabilities: []string{"mysql"}}}
	provider, err := localProviderFor(engineMySQL, mariadb)
	if err != nil {
		t.Fatalf("mariadb discovery: %v", err)
	}
	if provider.AppID != "mariadb" || provider.User != "root" || provider.Database != "mysql" {
		t.Fatalf("provider = %+v", provider)
	}

	// A package may name itself after the engine; both capability spellings are
	// what the store uses, so both are accepted.
	alias := []InstalledApp{{ID: "mysql", Capabilities: []string{"mariadb"}}}
	if provider, err = localProviderFor(engineMySQL, alias); err != nil || provider.AppID != "mysql" {
		t.Fatalf("alias provider = %+v err=%v", provider, err)
	}

	postgres := []InstalledApp{{ID: "postgresql", Capabilities: []string{"postgresql"}}}
	provider, err = localProviderFor(enginePostgres, postgres)
	if err != nil {
		t.Fatalf("postgres discovery: %v", err)
	}
	if provider.AppID != "postgresql" || provider.SocketFile != "" {
		t.Fatalf("provider = %+v", provider)
	}

	cases := []struct {
		name   string
		engine string
		apps   []InstalledApp
	}{
		{"nothing installed", engineMySQL, nil},
		{"wrong engine", engineMySQL, postgres},
		{"capability missing", engineMySQL, []InstalledApp{{ID: "mariadb", Capabilities: []string{"web-server"}}}},
		{"id is not a path component", engineMySQL, []InstalledApp{{ID: "../mariadb", Capabilities: []string{"mysql"}}}},
	}
	for _, tc := range cases {
		if _, err := localProviderFor(tc.engine, tc.apps); codeOf(err) != CodeLocalAdminUnavailable {
			t.Fatalf("%s: code = %s (%v)", tc.name, codeOf(err), err)
		}
	}
}

// localRunDir points paths.RunDir at a temporary directory, so a test never
// needs the machine's /run.
func localRunDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SAOPANEL_RUN_DIR", dir)
	return dir
}

func listenSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir socket dir: %v", err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	t.Cleanup(func() { l.Close() })
}

func TestDiscoverLocalServer(t *testing.T) {
	runDir := localRunDir(t)
	socket := filepath.Join(runDir, "mariadb", "mysqld.sock")
	listenSocket(t, socket)

	h := newHarness(t)
	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		return []InstalledApp{{ID: "mariadb", Capabilities: []string{"mysql"}}}, nil
	})
	ctx := context.Background()
	provider, err := h.module.discoverLocalServer(ctx, h.mysqlSource(t, "mdb"))
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if provider.socketPath() != socket {
		t.Fatalf("socket path = %q", provider.socketPath())
	}

	remote := Source{Engine: engineMySQL, DSNRedacted: "app:***@tcp(10.1.2.3:3306)/appdb"}
	if _, err := h.module.discoverLocalServer(ctx, remote); codeOf(err) != CodeLocalAdminUnavailable {
		t.Fatalf("remote host code = %s", codeOf(err))
	}

	// PostgreSQL's address is the socket directory, not a socket file.
	pgDir := filepath.Join(runDir, "postgresql")
	if err := os.MkdirAll(pgDir, 0o755); err != nil {
		t.Fatalf("mkdir postgres dir: %v", err)
	}
	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		return []InstalledApp{{ID: "postgresql", Capabilities: []string{"postgres"}}}, nil
	})
	pgProvider, err := h.module.discoverLocalServer(ctx, Source{
		Engine: enginePostgres, DSNRedacted: "postgres://app:REDACTED@127.0.0.1:5432/appdb",
	})
	if err != nil {
		t.Fatalf("postgres discover: %v", err)
	}
	if pgProvider.socketPath() != pgDir {
		t.Fatalf("postgres socket path = %q", pgProvider.socketPath())
	}

	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		return nil, nil
	})
	if _, err := h.module.discoverLocalServer(ctx, Source{
		Engine: engineMySQL, DSNRedacted: "app:***@tcp(127.0.0.1:3306)/appdb",
	}); codeOf(err) != CodeLocalAdminUnavailable {
		t.Fatalf("missing app code = %s", codeOf(err))
	}
}

func TestEnableLocalManagementRefusals(t *testing.T) {
	runDir := localRunDir(t)
	h := newHarness(t)
	h.mysqlSource(t, "mdb")
	ctx := approval.WithRole(context.Background(), "admin")

	// The app is installed, so the socket is what is missing.
	h.module.deps.LocalApps = LocalAppsFunc(func(context.Context) ([]InstalledApp, error) {
		return []InstalledApp{{ID: "mariadb", Capabilities: []string{"mysql"}}}, nil
	})
	if _, err := h.module.EnableLocalManagement(ctx, "mdb", "mdb"); codeOf(err) != CodeLocalAdminUnavailable {
		t.Fatalf("missing socket code = %s", codeOf(err))
	}

	// No app at all.
	listenSocket(t, filepath.Join(runDir, "mariadb", "mysqld.sock"))
	h.module.deps.LocalApps = nil
	if _, err := h.module.EnableLocalManagement(ctx, "mdb", "mdb"); codeOf(err) != CodeLocalAdminUnavailable {
		t.Fatalf("no app code = %s", codeOf(err))
	}

	// The confirm field is still required on the one-click path.
	if _, err := h.module.EnableLocalManagement(ctx, "mdb", "other"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("confirm code = %s", codeOf(err))
	}

	// A SQLite source keeps its no-credential path.
	h.register(t)
	if _, err := h.module.EnableLocalManagement(ctx, "app", "app"); err != nil {
		t.Fatalf("sqlite auto enable: %v", err)
	}
}

func TestLocalAdminSpecRoundTrip(t *testing.T) {
	runDir := localRunDir(t)
	provider := localProvider{
		AppID: "mariadb",
		localEngine: localEngine{
			Engine: engineMySQL, SocketFile: "mysqld.sock", User: "root", Database: "mysql",
		},
	}
	if provider.socketPath() != filepath.Join(runDir, "mariadb", "mysqld.sock") {
		t.Fatalf("socket path = %q", provider.socketPath())
	}
	spec, err := localAdminSpec(provider)
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	cfg, err := mysql.ParseDSN(spec.secretDSN)
	if err != nil {
		t.Fatalf("parse built dsn: %v", err)
	}
	if cfg.Net != "unix" || cfg.Addr != provider.socketPath() || cfg.User != "root" || cfg.DBName != "mysql" {
		t.Fatalf("built dsn = %+v", cfg)
	}
	// The same value must parse back: openAdminSession reads this file later.
	if _, err := parseAdminDSN(engineMySQL, spec.secretDSN); err != nil {
		t.Fatalf("parse back: %v", err)
	}

	pg := localProvider{
		AppID:       "postgresql",
		localEngine: localEngine{Engine: enginePostgres, User: "postgres", Database: "postgres"},
	}
	pgSpec, err := localAdminSpec(pg)
	if err != nil {
		t.Fatalf("postgres spec: %v", err)
	}
	back, err := parseAdminDSN(enginePostgres, pgSpec.secretDSN)
	if err != nil {
		t.Fatalf("postgres parse back: %v", err)
	}
	if back.engine != enginePostgres {
		t.Fatalf("postgres spec engine = %s", back.engine)
	}
}

// The socket shape exists only for the admin gate, and only inside the run
// directory: registration stays tcp-only and a socket elsewhere is refused.
func TestParseAdminDSNAllowsOnlyOwnSockets(t *testing.T) {
	runDir := localRunDir(t)
	inside := "root@unix(" + filepath.Join(runDir, "mariadb", "mysqld.sock") + ")/mysql"
	if _, err := parseAdminDSN(engineMySQL, inside); err != nil {
		t.Fatalf("socket under the run dir: %v", err)
	}
	outside := []string{
		"root@unix(/var/run/mysqld/mysqld.sock)/mysql",
		"root@unix(" + filepath.Join(runDir, "..", "x.sock") + ")/mysql",
		"root@unix(mariadb/mysqld.sock)/mysql",
		"root@unix(" + runDir + ")/mysql",
	}
	for _, dsn := range outside {
		if _, err := parseAdminDSN(engineMySQL, dsn); codeOf(err) != CodeDSNInvalid {
			t.Fatalf("%q: code = %s", dsn, codeOf(err))
		}
	}
	if _, err := parseRemoteDSN(engineMySQL, inside); codeOf(err) != CodeDSNInvalid {
		t.Fatalf("registration accepted a socket: %v", err)
	}
	unsafe := "root:pass@tcp(127.0.0.1:3306)/mysql?multiStatements=true"
	if _, err := parseAdminDSN(engineMySQL, unsafe); codeOf(err) != CodeDSNInvalid {
		t.Fatalf("unsafe options accepted: %v", err)
	}
}
