package agentcore

// P4d-4 route tests: a fake databaseUserBackend proves what the HTTP layer
// passes on, while the handlers' own validation and response shape decide the
// status. The approval tests use the real fixture in api_approval_test.go, so a
// token is a real signature bound to the real bytes.

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// apiDatabaseUserFake is the fixture backend: it records every call and returns
// one configured value or error. A per-call error lets a test pin the mapping
// without a second fake.
type apiDatabaseUserFake struct {
	users   []agentapi.DatabaseUser
	grants  []string
	err     error
	closed  int
	listDB  string
	grantDB string
	create  agentapi.DatabaseUserCreate
	grantIn agentapi.DatabaseGrantChange
	revoke  agentapi.DatabaseGrantChange
	delUser string
	delHost string
	pwdUser string
	pwdHost string
	pwd     string
	rootPwd string
}

func (f *apiDatabaseUserFake) ListUsers(_ context.Context, database string) ([]agentapi.DatabaseUser, error) {
	f.listDB = database
	return f.users, f.err
}

func (f *apiDatabaseUserFake) UserGrants(_ context.Context, user, host, database string) ([]string, error) {
	f.delUser, f.delHost, f.grantDB = user, host, database
	return f.grants, f.err
}

func (f *apiDatabaseUserFake) CreateUser(_ context.Context, in agentapi.DatabaseUserCreate) (agentapi.DatabaseUser, error) {
	f.create = in
	if f.err != nil {
		return agentapi.DatabaseUser{}, f.err
	}
	return agentapi.DatabaseUser{User: in.User, Host: in.Host, Role: "login"}, nil
}

func (f *apiDatabaseUserFake) DeleteUser(_ context.Context, user, host string) error {
	f.delUser, f.delHost = user, host
	return f.err
}

func (f *apiDatabaseUserFake) Grant(_ context.Context, in agentapi.DatabaseGrantChange) error {
	f.grantIn = in
	return f.err
}

func (f *apiDatabaseUserFake) Revoke(_ context.Context, in agentapi.DatabaseGrantChange) error {
	f.revoke = in
	return f.err
}

func (f *apiDatabaseUserFake) SetPassword(_ context.Context, user, host, password string) error {
	f.pwdUser, f.pwdHost, f.pwd = user, host, password
	return f.err
}

func (f *apiDatabaseUserFake) SetRootPassword(_ context.Context, password string) error {
	f.rootPwd = password
	return f.err
}

func (f *apiDatabaseUserFake) Close() error { f.closed++; return nil }

// databaseUserFixture is one registered server plus the fake session every route
// resolves. The server row is real: a handler that never reads it would pass a
// fake-only test but fail on a node with a renamed engine.
type databaseUserFixture struct {
	*databaseFixture
	backend *apiDatabaseUserFake
	server  databaserepo.Server
}

func newDatabaseUserFixture(t *testing.T, engine databaserepo.Engine,
	mode databaserepo.ManagementMode) *databaseUserFixture {
	t.Helper()
	fx := newDatabaseFixture(t)
	id := "maria"
	if engine == databaserepo.EnginePostgreSQL {
		id = "pg-main"
	}
	if engine == databaserepo.EngineSQLite {
		id = "sqlite"
	}
	srv := fx.addServer(t, databaserepo.Server{
		ID: id, Engine: engine, Name: "fixture " + id,
		Listen: "127.0.0.1:3306", ManagementMode: mode, Version: "11.4",
	})
	backend := &apiDatabaseUserFake{
		users:  []agentapi.DatabaseUser{{User: "app", Host: "%"}, {User: "report", Host: "localhost"}},
		grants: []string{"GRANT SELECT ON `app`.* TO 'app'@'%'"},
	}
	restore := setDatabaseUserBackend(func(got databaserepo.Server) (databaseUserBackend, error) {
		if got.ID != srv.ID || got.Engine != srv.Engine {
			t.Errorf("backend resolved for %+v, want %s/%s", got, srv.ID, srv.Engine)
		}
		return backend, nil
	})
	t.Cleanup(restore)
	return &databaseUserFixture{databaseFixture: fx, backend: backend, server: srv}
}

func (fx *databaseUserFixture) path(suffix string) string {
	return apiPathDatabaseServers + "/" + fx.server.ID + suffix
}

// TestAPIDatabaseUsersList pins the collection read: 200, the query's database
// is validated and forwarded, and every item is the engine's account shape.
func TestAPIDatabaseUsersList(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiGet(t, fx.s, fx.path("/users"), url.Values{"database": {"app"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseUserList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 || list.Items[0].User != "app" || list.Items[1].Host != "localhost" {
		t.Fatalf("items = %+v", list.Items)
	}
	if fx.backend.listDB != "app" {
		t.Fatalf("backend database = %q, want app", fx.backend.listDB)
	}
	if fx.backend.closed != 1 {
		t.Fatalf("backend closed %d times, want 1", fx.backend.closed)
	}
}

// TestAPIDatabaseUsersListRejectsBadQuery keeps the database query inside the
// closed set before the engine is opened.
func TestAPIDatabaseUsersListRejectsBadQuery(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiGet(t, fx.s, fx.path("/users"), url.Values{"database": {"app; DROP"}})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if fx.backend.closed != 0 {
		t.Fatal("an invalid query still opened the engine session")
	}
}

// TestAPIDatabaseUsersServerNotFound names the server the path addresses.
func TestAPIDatabaseUsersServerNotFound(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiGet(t, fx.s, apiPathDatabaseServers+"/ghost/users", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)
}

// TestAPIDatabaseUsersSQLiteUnsupported is the engine with no users at all: a
// 422 with its own code, never a fake empty list.
func TestAPIDatabaseUsersSQLiteUnsupported(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineSQLite, databaserepo.ManagementManaged)
	rec := apiGet(t, fx.s, fx.path("/users"), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeDatabaseUnsupported)
}

// TestAPIDatabaseUsersMethodNotAllowed keeps a claimed path at 405 with the
// methods it does serve, not a 404.
func TestAPIDatabaseUsersMethodNotAllowed(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiDo(t, fx.s, http.MethodPatch, fx.path("/users"), apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD, POST" {
		t.Fatalf("Allow = %q", allow)
	}
	rec = apiDo(t, fx.s, http.MethodGet, fx.path("/users/app/password"), apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "PUT" {
		t.Fatalf("password GET = %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// TestAPIDatabaseUsersGrantsList pins the grants read including the host query.
func TestAPIDatabaseUsersGrantsList(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiGet(t, fx.s, fx.path("/users/app/grants"), url.Values{"host": {"localhost"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	grants := dataAs[agentapi.DatabaseGrantList](t, envelopeOf(t, rec))
	if len(grants.Items) != 1 || !strings.Contains(grants.Items[0], "SELECT") {
		t.Fatalf("grants = %v", grants.Items)
	}
	if fx.backend.delHost != "localhost" {
		t.Fatalf("backend host = %q, want the query's host", fx.backend.delHost)
	}
}

// TestAPIDatabaseUsersNotFoundIsTyped maps the backend's sentinel to 404, so a
// missing account is not a 500 with a driver message.
func TestAPIDatabaseUsersNotFoundIsTyped(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	fx.backend.err = errDatabaseUserNotFound
	rec := apiGet(t, fx.s, fx.path("/users/ghost/grants"), nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseUserNotFound)
}

// TestAPIDatabaseAdminDSNReadsTheStoredFile covers the credential resolution a
// fake seam bypasses: the value comes from databaseSecrets and an absent file
// is an error rather than an empty DSN.
func TestAPIDatabaseAdminDSNReadsTheStoredFile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := newRootedAPIServer(t, root)
	ref, err := s.dbsecrets.Write("maria", "saopanel:secret@tcp(127.0.0.1:3306)/")
	if err != nil {
		t.Fatalf("store secret: %v", err)
	}
	if ref == "" {
		t.Fatal("secret reference is empty")
	}
	dsn, err := s.databaseAdminDSN("maria")
	if err != nil || dsn != "saopanel:secret@tcp(127.0.0.1:3306)/" {
		t.Fatalf("dsn = %q, err = %v", dsn, err)
	}
	if _, err := s.databaseAdminDSN("ghost"); err == nil {
		t.Fatal("a missing DSN read succeeded")
	}
	if _, err := s.databaseAdminDSN("../escape"); err == nil {
		t.Fatal("an unsafe id was accepted")
	}
}

// TestAPIDatabaseUsersApprovalRequired exercises the real gate: no token is 403
// and a token signed for this exact request creates the account.
func TestAPIDatabaseUsersApprovalRequired(t *testing.T) {
	fx := newApprovalFixture(t)
	repo := databaserepo.New(fx.db.SQL(), approvalTestNode, fx.clock.Now)
	if _, err := repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "maria", Engine: databaserepo.EngineMariaDB, Name: "MariaDB",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementManaged,
	}); err != nil {
		t.Fatalf("create server: %v", err)
	}
	backend := &apiDatabaseUserFake{}
	restore := setDatabaseUserBackend(func(databaserepo.Server) (databaseUserBackend, error) {
		return backend, nil
	})
	t.Cleanup(restore)

	path := apiPathDatabaseServers + "/maria/users"
	body := jsonBytes(t, agentapi.DatabaseUserCreate{
		User: "app", Host: "%", Password: "s3cret-value",
	})
	rec := fx.do(t, http.MethodPost, path, body, "")
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)
	if backend.create.User != "" {
		t.Fatal("an unapproved create reached the engine")
	}

	token := fx.mint(t, apiToolDatabaseUser, http.MethodPost, path, body, nil)
	if rec := fx.do(t, http.MethodPost, path, body, token); rec.Code != http.StatusCreated {
		t.Fatalf("approved create: status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.create.User != "app" || backend.create.Password != "s3cret-value" {
		t.Fatalf("backend received %+v", backend.create)
	}
}

// TestAPIDatabaseUsersTokenMustMatchTool refuses a token for another tool, so a
// database.write approval cannot be replayed as an account create.
func TestAPIDatabaseUsersTokenMustMatchTool(t *testing.T) {
	fx := newApprovalFixture(t)
	repo := databaserepo.New(fx.db.SQL(), approvalTestNode, fx.clock.Now)
	if _, err := repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "maria", Engine: databaserepo.EngineMariaDB, Name: "MariaDB",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementManaged,
	}); err != nil {
		t.Fatalf("create server: %v", err)
	}
	restore := setDatabaseUserBackend(func(databaserepo.Server) (databaseUserBackend, error) {
		return &apiDatabaseUserFake{}, nil
	})
	t.Cleanup(restore)
	path := apiPathDatabaseServers + "/maria/users"
	body := jsonBytes(t, agentapi.DatabaseUserCreate{User: "app", Host: "%", Password: "s3cret-value"})
	token := fx.mint(t, apiToolDatabaseWrite, http.MethodPost, path, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, path, body, token),
		http.StatusForbidden, codeApprovalToolMismatch)
}

// TestDatabaseUserToolRiskTable pins the risk class each tool id declares, which
// is what a panel signs and the verifier compares.
func TestDatabaseUserToolRiskTable(t *testing.T) {
	want := map[string]string{
		apiToolDatabaseUser:        apiApprovalRiskWrite,
		apiToolDatabaseGrant:       apiApprovalRiskWrite,
		apiToolDatabaseUserDelete:  apiApprovalRiskDestructive,
		apiToolDatabaseGrantDelete: apiApprovalRiskDestructive,
		apiToolDatabasePassword:    apiApprovalRiskDestructive,
	}
	for tool, risk := range want {
		if got := toolRisk(tool); got != risk {
			t.Errorf("toolRisk(%q) = %q, want %q", tool, got, risk)
		}
	}
}

// TestAPIDatabaseUsersNoAdminDSN is the fail-closed path: a managed server with
// no stored DSN cannot be managed, and the answer says so instead of opening a
// connection with an empty credential.
func TestAPIDatabaseUsersNoAdminDSN(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.addServer(t, databaserepo.Server{
		ID: "maria", Engine: databaserepo.EngineMariaDB, Name: "MariaDB",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementManaged,
	})
	rec := apiGet(t, fx.s, apiPathDatabaseServers+"/maria/users", nil)
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeDatabaseUnavailable)
}
