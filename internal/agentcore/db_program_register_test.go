package agentcore

// P9-2 §3.1.1 tests: the install hook's contract. No engine runs: the login
// check is the file's test seam, and the socket is a real unix listener so the
// discovery path is exercised against the filesystem it will meet.

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
)

// programFixture is one agent root with a node database, the secret store and a
// registrar whose socket window is zero and whose engine login is faked.
type programFixture struct {
	root     string
	runDir   string
	manifest string
	db       *store.DB
	repo     *databaserepo.Repo
	secrets  *databaseSecrets
	logs     *syncBuffer
	reg      *databaseProgramRegistrar
}

func newProgramFixture(t *testing.T) *programFixture {
	t.Helper()
	root := t.TempDir()
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	logs := &syncBuffer{}
	fx := &programFixture{
		root: root, runDir: filepath.Join(root, "run"),
		manifest: filepath.Join(root, "share", "manifests"),
		db:       db, repo: databaserepo.New(db.SQL(), "n_test", time.Now),
		secrets: newDatabaseSecrets(root), logs: logs,
	}
	for _, dir := range []string{fx.runDir, fx.manifest} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	fx.reg = newDatabaseProgramRegistrar(root, fx.manifest, fx.repo, fx.secrets,
		slog.New(slog.NewTextHandler(logs, nil)))
	fx.reg.runDir = fx.runDir
	fx.reg.socketWait = 0
	fx.reg.verify = acceptAdminDSN
	return fx
}

// acceptAdminDSN is the default fake: every well-formed candidate logs in.
func acceptAdminDSN(context.Context, databaserepo.Engine, string) error { return nil }

// rejectAdminDSN models an engine that accepts none of the local auth paths.
func rejectAdminDSN(context.Context, databaserepo.Engine, string) error {
	return errors.New("refused")
}

// socket creates a real unix socket under the run slot of one app.
func (fx *programFixture) socket(t *testing.T, app, name string) string {
	t.Helper()
	dir := filepath.Join(fx.runDir, app)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir socket dir: %v", err)
	}
	path := filepath.Join(dir, name)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix %s: %v", path, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return path
}

// secretPath is where the agent stores one program's admin DSN.
func (fx *programFixture) secretPath(app string) string {
	return filepath.Join(fx.root, "state", "secrets", "databases", app+".dsn")
}

// serverRow reads the program's registry row or fails.
func (fx *programFixture) serverRow(t *testing.T, app string) databaserepo.Server {
	t.Helper()
	row, err := fx.repo.GetServer(context.Background(), app)
	if err != nil {
		t.Fatalf("get server %s: %v", app, err)
	}
	return row
}

// mariadbProgram is the manifest shape the hook classifies.
func mariadbProgram() manifest.Manifest {
	return manifest.Manifest{ID: "mariadb", Name: "MariaDB", Version: "11.4.2"}
}

// TestDatabaseProgramHookCreatesManagedRowAndDSN is the gap's core: one install
// leaves one managed row, a stored 0600 DSN and a program card that can manage
// the server immediately.
func TestDatabaseProgramHookCreatesManagedRowAndDSN(t *testing.T) {
	fx := newProgramFixture(t)
	socket := fx.socket(t, "mariadb", "mysqld.sock")
	if err := fx.reg.RegisterInstalledProgram(context.Background(), mariadbProgram()); err != nil {
		t.Fatalf("register: %v", err)
	}
	row := fx.serverRow(t, "mariadb")
	if row.Engine != databaserepo.EngineMariaDB || row.ManagementMode != databaserepo.ManagementManaged {
		t.Fatalf("row = %+v, want a managed MariDB row", row)
	}
	if row.Listen != socket {
		t.Fatalf("listen = %q, want the discovered socket %q", row.Listen, socket)
	}
	if row.Version != "11.4.2" || row.Name != "MariaDB" {
		t.Fatalf("row identity = %+v", row)
	}
	if row.SecretRef != "state/secrets/databases/mariadb.dsn" {
		t.Fatalf("secret_ref = %q", row.SecretRef)
	}
	raw, err := os.ReadFile(fx.secretPath("mariadb"))
	if err != nil {
		t.Fatalf("read stored DSN: %v", err)
	}
	if !strings.HasPrefix(string(raw), "root@unix("+socket) {
		t.Fatalf("stored DSN does not name the socket (value withheld)")
	}
	info, err := os.Stat(fx.secretPath("mariadb"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %v, %v; want 0600", info, err)
	}
	rows, err := fx.repo.ListServers(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("servers = %d, %v; want exactly the program's row", len(rows), err)
	}
}

// TestDatabaseProgramHookIsIdempotent: a reinstall and an upgrade must not add a
// server, rotate the credential, or bump the row when nothing changed.
func TestDatabaseProgramHookIsIdempotent(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	app := mariadbProgram()
	if err := fx.reg.RegisterInstalledProgram(context.Background(), app); err != nil {
		t.Fatalf("first register: %v", err)
	}
	first := fx.serverRow(t, "mariadb")
	secret, err := os.ReadFile(fx.secretPath("mariadb"))
	if err != nil {
		t.Fatalf("read secret: %v", err)
	}
	if err := fx.reg.RegisterInstalledProgram(context.Background(), app); err != nil {
		t.Fatalf("second register: %v", err)
	}
	second := fx.serverRow(t, "mariadb")
	if second.ResourceVersion != first.ResourceVersion {
		t.Fatalf("resource_version moved on an unchanged reinstall: %d -> %d",
			first.ResourceVersion, second.ResourceVersion)
	}
	again, err := os.ReadFile(fx.secretPath("mariadb"))
	if err != nil || string(again) != string(secret) {
		t.Fatalf("the credential was rotated by a reinstall")
	}
	app.Version = "11.4.3"
	if err := fx.reg.RegisterInstalledProgram(context.Background(), app); err != nil {
		t.Fatalf("upgrade register: %v", err)
	}
	third := fx.serverRow(t, "mariadb")
	if third.Version != "11.4.3" || third.ResourceVersion != first.ResourceVersion+1 {
		t.Fatalf("upgrade row = %+v, want the new version at the next resource_version", third)
	}
	if rows, err := fx.repo.ListServers(context.Background()); err != nil || len(rows) != 1 {
		t.Fatalf("servers after upgrade = %d, %v; want one", len(rows), err)
	}
}

// TestDatabaseProgramHookLeavesAdoptedRow: the advanced "existing server" flow
// owns its row. The hook links the card to it and writes nothing.
func TestDatabaseProgramHookLeavesAdoptedRow(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	adopted, err := fx.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "mariadb", Engine: databaserepo.EngineMariaDB, Name: "operator MariaDB",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementAdopted,
		Version: "10.11",
	})
	if err != nil {
		t.Fatalf("seed adopted row: %v", err)
	}
	if err := fx.reg.RegisterInstalledProgram(context.Background(), mariadbProgram()); err != nil {
		t.Fatalf("register: %v", err)
	}
	row := fx.serverRow(t, "mariadb")
	if row.ManagementMode != databaserepo.ManagementAdopted || row.Name != adopted.Name ||
		row.Listen != adopted.Listen || row.Version != adopted.Version {
		t.Fatalf("the adopted row was rewritten: %+v", row)
	}
	if row.SecretRef != "" {
		t.Fatalf("secret_ref = %q, want the adopted row's own credential policy", row.SecretRef)
	}
	if _, err := os.Stat(fx.secretPath("mariadb")); !os.IsNotExist(err) {
		t.Fatalf("a credential was written for an adopted row: %v", err)
	}
}

// TestDatabaseProgramHookWithoutCredentialLinksRow: an engine that accepts no
// local login still leaves a managed row, because the card must be able to offer
// the explicit initialize action.
func TestDatabaseProgramHookWithoutCredentialLinksRow(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	fx.reg.verify = rejectAdminDSN
	if err := fx.reg.RegisterInstalledProgram(context.Background(), mariadbProgram()); err != nil {
		t.Fatalf("register: %v", err)
	}
	row := fx.serverRow(t, "mariadb")
	if row.SecretRef != "" {
		t.Fatalf("secret_ref = %q, want none", row.SecretRef)
	}
	if _, err := os.Stat(fx.secretPath("mariadb")); !os.IsNotExist(err) {
		t.Fatalf("a secret file exists without a verified login: %v", err)
	}
	if strings.Contains(fx.logs.String(), "unix(") {
		t.Fatalf("the agent log quotes a candidate DSN: %s", fx.logs.String())
	}
}

// TestDatabaseProgramHookSecretFailureLeavesNoOrphan: when the credential cannot
// be written, the row this run created is rolled back and no file survives. The
// app is still installed; the explicit initialize action links it again.
func TestDatabaseProgramHookSecretFailureLeavesNoOrphan(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	// state/secrets as a file: MkdirAll of the directory below it must fail.
	if err := os.MkdirAll(filepath.Join(fx.root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.root, "state", "secrets"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := fx.reg.RegisterInstalledProgram(context.Background(), mariadbProgram())
	if err == nil {
		t.Fatal("the hook succeeded although the credential could not be stored")
	}
	if _, rowErr := fx.repo.GetServer(context.Background(), "mariadb"); !errors.Is(rowErr, databaserepo.ErrNotFound) {
		t.Fatalf("a server row survived the failed link: %v", rowErr)
	}
	if _, statErr := os.Stat(fx.secretPath("mariadb")); statErr == nil {
		t.Fatal("a secret file survived the failed link")
	}
	entries, readErr := os.ReadDir(filepath.Join(fx.root, "state"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".dsn-") {
			t.Fatalf("a temporary secret file survived: %s", entry.Name())
		}
	}
}

// TestDatabaseProgramHookStoresPackageDSNWithoutLoggingIt: the package-provided
// connection string is used as-is once verified, and its password never reaches
// the agent log.
func TestDatabaseProgramHookStoresPackageDSNWithoutLoggingIt(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	const packageDSN = "root:TOPSECRET@unix(/run/saopanel/mariadb/mysqld.sock)/"
	dataDir := filepath.Join(fx.root, "data", "mariadb")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "admin.dsn"), []byte(packageDSN), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.reg.verify = func(_ context.Context, _ databaserepo.Engine, dsn string) error {
		if dsn == packageDSN {
			return nil
		}
		return errors.New("refused")
	}
	if err := fx.reg.RegisterInstalledProgram(context.Background(), mariadbProgram()); err != nil {
		t.Fatalf("register: %v", err)
	}
	raw, err := os.ReadFile(fx.secretPath("mariadb"))
	if err != nil || string(raw) != packageDSN {
		t.Fatalf("stored DSN is not the package's (value withheld): %v", err)
	}
	if strings.Contains(fx.logs.String(), "TOPSECRET") {
		t.Fatalf("the agent log leaked the package credential")
	}
}

// TestAppstoreInstallHookRegistersDatabaseProgram pins the executor-side hook:
// the install row registers, a stop row does not, and a non-database app is
// ignored.
func TestAppstoreInstallHookRegistersDatabaseProgram(t *testing.T) {
	fx := newProgramFixture(t)
	fx.socket(t, "mariadb", "mysqld.sock")
	writeDatabaseProgramManifest(t, fx.manifest, "mariadb", "MariaDB", "11.4.2")
	writeDatabaseProgramManifest(t, fx.manifest, "alpha", "Alpha", "1.0.0")
	jobs := jobrepo.New(fx.db.SQL(), "n_test", time.Now)
	ctx := context.Background()

	install, err := jobs.Create(ctx, jobrepo.Job{ID: "j_install", Kind: "appstore.install",
		SpecJSON: `{"app_id":"mariadb","action":"install"}`})
	if err != nil {
		t.Fatalf("create install row: %v", err)
	}
	appstoreRegisterDatabaseProgram(ctx, &JobContext{Job: install, repo: jobs}, fx.reg, "mariadb")
	row := fx.serverRow(t, "mariadb")
	if row.ManagementMode != databaserepo.ManagementManaged || row.SecretRef == "" {
		t.Fatalf("install hook row = %+v", row)
	}

	stop, err := jobs.Create(ctx, jobrepo.Job{ID: "j_stop", Kind: "appstore.stop",
		SpecJSON: `{"app_id":"mariadb","action":"stop"}`})
	if err != nil {
		t.Fatalf("create stop row: %v", err)
	}
	appstoreRegisterDatabaseProgram(ctx, &JobContext{Job: stop, repo: jobs}, fx.reg, "mariadb")
	if rows, _ := fx.repo.ListServers(ctx); len(rows) != 1 {
		t.Fatalf("a stop added a server: %d rows", len(rows))
	}

	alpha, err := jobs.Create(ctx, jobrepo.Job{ID: "j_alpha", Kind: "appstore.start",
		SpecJSON: `{"app_id":"alpha","action":"start"}`})
	if err != nil {
		t.Fatalf("create alpha row: %v", err)
	}
	appstoreRegisterDatabaseProgram(ctx, &JobContext{Job: alpha, repo: jobs}, fx.reg, "alpha")
	if rows, _ := fx.repo.ListServers(ctx); len(rows) != 1 {
		t.Fatalf("a non-database app registered a server: %d rows", len(rows))
	}
}

// writeDatabaseProgramManifest writes a minimal valid manifest (a container
// image needs no uninstall list, no artefact and no unit).
func writeDatabaseProgramManifest(t *testing.T, dir, id, name, version string) {
	t.Helper()
	body := "id: " + id + "\nname: " + name + "\nversion: \"" + version + "\"\n" +
		"build: sao-r1\nruntime:\n  kind: docker\ndocker:\n  image: example/" + id + ":1\n"
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if _, err := manifest.Load(filepath.Join(dir, id+".yaml")); err != nil {
		t.Fatalf("test manifest is invalid: %v", err)
	}
}
