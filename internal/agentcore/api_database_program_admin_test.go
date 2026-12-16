package agentcore

// P9-2: the explicit initialize action's HTTP contract. The engine login is the
// verifier seam, so these cases pin what the agent does with a verified
// credential, a refused one, a wrong confirm and a program that is not there.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const programAdminPassword = "AdminPassw0rd!"

// seedProgram adds one installed database program to the ledger.
func seedProgram(t *testing.T, fx *databaseWriteFixture, id, name string) {
	t.Helper()
	repo := appstorerepo.New(fx.db.SQL(), "n_test", fx.clock.Now)
	if _, err := repo.Put(context.Background(), appstorerepo.Record{
		ID: id, Version: "11.4.2", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/" + id + "/11.4.2",
		State:      appstorerepo.Running, Unit: "saopanel-" + id + ".service",
		Capabilities: []string{},
	}); err != nil {
		t.Fatalf("seed program %s: %v", id, err)
	}
}

// programAdminBody is one credential request for a MariaDB program.
func programAdminBody(socket, confirm string) agentapi.DatabaseProgramAdminConnection {
	return agentapi.DatabaseProgramAdminConnection{
		User: "root", Password: programAdminPassword, Socket: socket, Confirm: confirm,
	}
}

// TestAPIDatabaseProgramAdminConnectionInitializes is the happy path: verified
// login, stored 0600 DSN, linked row, and a card that reports ready.
func TestAPIDatabaseProgramAdminConnectionInitializes(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "mariadb", "MariaDB")
	defer setDatabaseDSNVerifier(func(context.Context, databaserepo.Engine, string) error {
		return nil
	})()
	socket := filepath.Join(t.TempDir(), "mysqld.sock")
	target := apiPathDatabasePrograms + "/mariadb/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, programAdminBody(socket, "mariadb"))

	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseProgramAdminResult](t, envelopeOf(t, rec))
	if got.ServerID != "mariadb" || got.AdminConnection != "ready" || got.Listen != socket {
		t.Fatalf("result = %+v", got)
	}
	for _, forbidden := range []string{programAdminPassword, `"dsn"`, "secret_ref"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, rec.Body)
		}
	}
	row, err := fx.repo.GetServer(context.Background(), "mariadb")
	if err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.Engine != databaserepo.EngineMariaDB || row.ManagementMode != databaserepo.ManagementManaged ||
		row.Listen != socket || row.SecretRef != "state/secrets/databases/mariadb.dsn" {
		t.Fatalf("row = %+v", row)
	}
	raw, err := os.ReadFile(secretPath(fx.root, "mariadb"))
	if err != nil || !strings.Contains(string(raw), programAdminPassword) {
		t.Fatalf("the verified DSN was not stored: %v", err)
	}
	if info, err := os.Stat(secretPath(fx.root, "mariadb")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %v, %v", info, err)
	}

	rec = fx.do(t, http.MethodGet, apiPathDatabasePrograms+"/mariadb", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("program get = %d (%s)", rec.Code, rec.Body)
	}
	card := dataAs[agentapi.DatabaseProgram](t, envelopeOf(t, rec))
	if card.ServerID != "mariadb" || card.AdminConnection != "ready" || card.Socket != socket {
		t.Fatalf("card = %+v", card)
	}
	if strings.Contains(rec.Body.String(), programAdminPassword) {
		t.Fatal("the program card leaked the credential")
	}
}

// TestAPIDatabaseProgramAdminConnectionRefusedWritesNothing: a login the engine
// refuses is a 422, and it leaves neither a row nor a secret behind.
func TestAPIDatabaseProgramAdminConnectionRefusedWritesNothing(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "mariadb", "MariaDB")
	defer setDatabaseDSNVerifier(rejectDatabaseAdminLogin)()
	socket := filepath.Join(t.TempDir(), "mysqld.sock")
	target := apiPathDatabasePrograms + "/mariadb/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, programAdminBody(socket, "mariadb"))

	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeDatabaseProgramCredentialRefused)
	if _, err := fx.repo.GetServer(context.Background(), "mariadb"); !isRepoNotFound(err) {
		t.Fatalf("a row was created for a refused credential: %v", err)
	}
	if _, err := os.Stat(secretPath(fx.root, "mariadb")); err == nil {
		t.Fatal("a secret was stored for a refused credential")
	}
	if strings.Contains(rec.Body.String(), programAdminPassword) {
		t.Fatal("the refusal echoed the password")
	}
}

// rejectDatabaseAdminLogin is an engine that says no to every credential.
func rejectDatabaseAdminLogin(context.Context, databaserepo.Engine, string) error {
	return errors.New("the engine refused the login")
}

// isRepoNotFound reports the repository's typed absence.
func isRepoNotFound(err error) bool { return errors.Is(err, databaserepo.ErrNotFound) }

// TestAPIDatabaseProgramAdminConnectionConfirmRequired: the action repeats the
// program id, and a mismatch is refused before the engine is contacted.
func TestAPIDatabaseProgramAdminConnectionConfirmRequired(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "mariadb", "MariaDB")
	called := false
	defer setDatabaseDSNVerifier(func(context.Context, databaserepo.Engine, string) error {
		called = true
		return nil
	})()
	target := apiPathDatabasePrograms + "/mariadb/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, programAdminBody("/tmp/mysqld.sock", "other"))
	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	if called {
		t.Fatal("the engine was contacted for a request with the wrong confirm")
	}
	if _, err := fx.repo.GetServer(context.Background(), "mariadb"); err == nil {
		t.Fatal("a row was created for a request with the wrong confirm")
	}
}

// TestAPIDatabaseProgramAdminConnectionUnknownProgram: the path must name an
// installed database program, not a registry id.
func TestAPIDatabaseProgramAdminConnectionUnknownProgram(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	target := apiPathDatabasePrograms + "/ghost/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, programAdminBody("/tmp/mysqld.sock", "ghost"))
	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseProgramNotFound)
}

// TestAPIDatabaseProgramAdminConnectionRefusesAdoptedRow: an operator's adopted
// server keeps its own credential policy; the action must not replace it.
func TestAPIDatabaseProgramAdminConnectionRefusesAdoptedRow(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "mariadb", "MariaDB")
	if _, err := fx.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "mariadb", Engine: databaserepo.EngineMariaDB, Name: "operator MariaDB",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementAdopted,
		Version: "10.11",
	}); err != nil {
		t.Fatalf("seed adopted row: %v", err)
	}
	defer setDatabaseDSNVerifier(func(context.Context, databaserepo.Engine, string) error {
		return nil
	})()
	target := apiPathDatabasePrograms + "/mariadb/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, programAdminBody("/tmp/mysqld.sock", "mariadb"))
	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	wantAPIError(t, rec, http.StatusConflict, codeDatabaseProgramNotManaged)
	if _, err := os.Stat(secretPath(fx.root, "mariadb")); err == nil {
		t.Fatal("a secret was written for an adopted row")
	}
}

// TestDatabaseProgramAdminToolIsDestructive pins the risk class the panel mints
// and the agent checks: replacing a management credential is destructive.
func TestDatabaseProgramAdminToolIsDestructive(t *testing.T) {
	if got := toolRisk(apiToolDatabaseProgramAdmin); got != apiApprovalRiskDestructive {
		t.Fatalf("toolRisk(%s) = %q, want destructive", apiToolDatabaseProgramAdmin, got)
	}
}

// TestAPIDatabaseProgramsCardReportsAdminConnection: the card links to the
// registry row the install hook created and reports whether its credential is
// usable. A stale reference (file gone) is "required", not a false "ready".
func TestAPIDatabaseProgramsCardReportsAdminConnection(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "mariadb", "MariaDB")
	const dsn = "root@unix(/run/saopanel/mariadb/mysqld.sock)/"
	ref, err := fx.s.dbsecrets.Write("mariadb", dsn)
	if err != nil {
		t.Fatalf("seed secret: %v", err)
	}
	if _, err := fx.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "mariadb", Engine: databaserepo.EngineMariaDB, Name: "MariaDB",
		Listen:         "/run/saopanel/mariadb/mysqld.sock",
		ManagementMode: databaserepo.ManagementManaged, Version: "11.4.2", SecretRef: ref,
	}); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	rec := fx.do(t, http.MethodGet, apiPathDatabasePrograms, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseProgramList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 {
		t.Fatalf("items = %+v", list.Items)
	}
	card := list.Items[0]
	if card.ServerID != "mariadb" || card.AdminConnection != "ready" ||
		card.Socket != "/run/saopanel/mariadb/mysqld.sock" {
		t.Fatalf("card = %+v", card)
	}
	if strings.Contains(rec.Body.String(), "unix(") {
		t.Fatal("the program list leaked the DSN")
	}
	if err := fx.s.dbsecrets.Remove("mariadb"); err != nil {
		t.Fatalf("remove secret: %v", err)
	}
	rec = fx.do(t, http.MethodGet, apiPathDatabasePrograms, nil, "")
	card = dataAs[agentapi.DatabaseProgramList](t, envelopeOf(t, rec)).Items[0]
	if card.AdminConnection != "required" {
		t.Fatalf("admin_connection = %q after the file disappeared, want required",
			card.AdminConnection)
	}
}

// TestAPIDatabaseProgramAdminConnectionFromDSN: a pasted connection string is
// accepted as-is, and the row's listen is read back out of it instead of being
// guessed from the app tree.
func TestAPIDatabaseProgramAdminConnectionFromDSN(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	seedProgram(t, fx, "postgresql", "PostgreSQL")
	defer setDatabaseDSNVerifier(func(context.Context, databaserepo.Engine, string) error {
		return nil
	})()
	const dsn = "postgres://postgres:TOPSECRET@127.0.0.1:5433/postgres?sslmode=disable"
	target := apiPathDatabasePrograms + "/postgresql/" + databaseProgramAdminConnectionRoute
	body := jsonBytes(t, agentapi.DatabaseProgramAdminConnection{DSN: dsn, Confirm: "postgresql"})
	rec := fx.call(t, apiToolDatabaseProgramAdmin, http.MethodPost, target, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseProgramAdminResult](t, envelopeOf(t, rec))
	if got.Listen != "127.0.0.1:5433" {
		t.Fatalf("listen = %q, want the DSN's address", got.Listen)
	}
	row, err := fx.repo.GetServer(context.Background(), "postgresql")
	if err != nil || row.Listen != "127.0.0.1:5433" {
		t.Fatalf("row = %+v, %v", row, err)
	}
	if strings.Contains(rec.Body.String(), "TOPSECRET") {
		t.Fatal("the response leaked the pasted DSN")
	}
	if raw, err := os.ReadFile(secretPath(fx.root, "postgresql")); err != nil || string(raw) != dsn {
		t.Fatalf("stored DSN is not the supplied one: %v", err)
	}
}
