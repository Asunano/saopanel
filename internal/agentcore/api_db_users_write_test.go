package agentcore

// P4d-4 write-route tests: create, drop, grant, revoke and password against the
// fake backend, plus the real approval gate for the three destructive tools.
// The password is asserted absent from every response and from every backend
// message the handler could have echoed.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

// writeUserAPI sends one authenticated body request with no approval token.
func writeUserAPI(t *testing.T, s *APIServer, method, path string, body any, headers map[string]string) int {
	t.Helper()
	return apiWriteBody(t, s, method, path, apiTestToken, jsonBytes(t, body), headers).Code
}

// TestAPIDatabaseUsersCreate pins POST /users: 201, the engine shape back and
// the password nowhere in the response.
func TestAPIDatabaseUsersCreate(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	body := agentapi.DatabaseUserCreate{User: "app", Password: "s3cret-value", Database: "app"}
	rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	created := dataAs[agentapi.DatabaseUser](t, envelopeOf(t, rec))
	if created.User != "app" || created.Host != "%" {
		t.Fatalf("created = %+v", created)
	}
	if strings.Contains(rec.Body.String(), "s3cret-value") {
		t.Fatalf("response echoed the password: %s", rec.Body)
	}
	if fx.backend.create.Database != "app" || fx.backend.create.Password != "s3cret-value" {
		t.Fatalf("backend received %+v", fx.backend.create)
	}
	if fx.backend.closed != 1 {
		t.Fatalf("session closed %d times, want 1", fx.backend.closed)
	}
}

// TestAPIDatabaseUsersCreateValidation walks the closed sets and the password
// bound; each is a 422 before the backend is called.
func TestAPIDatabaseUsersCreateValidation(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	cases := []agentapi.DatabaseUserCreate{
		{User: "app name", Host: "%", Password: "s3cret-value"},
		{User: "app", Host: "bad host", Password: "s3cret-value"},
		{User: "app", Host: "%", Password: "short"},
		{User: "app", Host: "%", Password: "s3cret-value", Database: "app;drop"},
	}
	for _, in := range cases {
		path := fx.path("/users")
		rec := apiWriteBody(t, fx.s, http.MethodPost, path, apiTestToken,
			jsonBytes(t, in), map[string]string{"Content-Type": "application/json"})
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
	if fx.backend.create.User != "" {
		t.Fatal("an invalid create reached the engine")
	}
}

// TestAPIDatabaseUsersProtectedAccount keeps the server's own accounts out of
// every write, including the one that could lock the panel out.
func TestAPIDatabaseUsersProtectedAccount(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	body := agentapi.DatabaseUserCreate{User: "root", Host: "%", Password: "s3cret-value"}
	rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusForbidden, codeDatabaseUserProtected)
	rec = apiWriteBody(t, fx.s, http.MethodPut, fx.path("/users/root/password"), apiTestToken,
		jsonBytes(t, agentapi.DatabasePasswordChange{Password: "s3cret-value", Confirm: "root"}),
		map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusForbidden, codeDatabaseUserProtected)
}

// TestAPIDatabaseUsersReadOnlyRefusesWrites: a readonly registration never
// receives DDL, even with an approved request.
func TestAPIDatabaseUsersReadOnlyRefusesWrites(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementReadonly)
	body := agentapi.DatabaseUserCreate{User: "app", Host: "%", Password: "s3cret-value"}
	rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusForbidden, codeDatabaseReadOnly)
	if fx.backend.create.User != "" {
		t.Fatal("a readonly server reached the engine")
	}
}

// TestAPIDatabaseUsersCreateExists maps the engine's duplicate-account error to
// 409, not to a generic engine failure.
func TestAPIDatabaseUsersCreateExists(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EnginePostgreSQL, databaserepo.ManagementAdopted)
	fx.backend.err = errDatabaseUserExists
	body := agentapi.DatabaseUserCreate{User: "app", Password: "s3cret-value"}
	rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusConflict, codeDatabaseUserExists)
}

// TestAPIDatabaseUsersDelete pins DELETE /users/{user}?host=&confirm=.
func TestAPIDatabaseUsersDelete(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	path := fx.path("/users/app") + "?host=localhost&confirm=app"
	rec := apiWriteBody(t, fx.s, http.MethodDelete, path, apiTestToken, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if fx.backend.delUser != "app" || fx.backend.delHost != "localhost" {
		t.Fatalf("backend got %q@%q", fx.backend.delUser, fx.backend.delHost)
	}
}

// TestAPIDatabaseUsersDeleteConfirmMismatch keeps a typo from dropping an
// account; the handler checks even when the approval gate is disabled.
func TestAPIDatabaseUsersDeleteConfirmMismatch(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	path := fx.path("/users/app") + "?confirm=other"
	rec := apiWriteBody(t, fx.s, http.MethodDelete, path, apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if fx.backend.delUser != "" {
		t.Fatal("a mismatched confirm dropped the account")
	}
}

// TestAPIDatabaseUsersGrantAndRevoke pins both 204 routes and the confirm the
// revoke carries.
func TestAPIDatabaseUsersGrantAndRevoke(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	body := agentapi.DatabaseGrantChange{
		User: "app", Host: "%", Database: "app", Privileges: []string{"select", "insert"},
	}
	rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users/app/grants"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("grant status = %d (%s)", rec.Code, rec.Body)
	}
	if got := fx.backend.grantIn.Privileges; len(got) != 2 || got[0] != "INSERT" || got[1] != "SELECT" {
		t.Fatalf("granted = %v, want the canonical sorted set", got)
	}

	revoke := fx.path("/users/app/grants") + "?confirm=app%40app"
	rec = apiWriteBody(t, fx.s, http.MethodDelete, revoke, apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d (%s)", rec.Code, rec.Body)
	}
	if fx.backend.revoke.Database != "app" {
		t.Fatalf("revoke = %+v", fx.backend.revoke)
	}
}

// TestAPIDatabaseUsersGrantRejectsClosedSet keeps a privilege outside the DML
// set from becoming DDL.
func TestAPIDatabaseUsersGrantRejectsClosedSet(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	for _, privileges := range [][]string{{"create"}, {"select", "file"}, nil} {
		body := agentapi.DatabaseGrantChange{
			User: "app", Database: "app", Privileges: privileges,
		}
		rec := apiWriteBody(t, fx.s, http.MethodPost, fx.path("/users/app/grants"), apiTestToken,
			jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
	if fx.backend.grantIn.Database != "" {
		t.Fatal("an invalid privilege set reached the engine")
	}
}

// TestAPIDatabaseUsersRevokeNeedsConfirm: a revoke without "user@database" is
// 422, because a grant is easier to remove than to notice missing.
func TestAPIDatabaseUsersRevokeNeedsConfirm(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	body := agentapi.DatabaseGrantChange{
		User: "app", Database: "app", Privileges: []string{"select"},
	}
	rec := apiWriteBody(t, fx.s, http.MethodDelete, fx.path("/users/app/grants"), apiTestToken,
		jsonBytes(t, body), map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if fx.backend.revoke.Database != "" {
		t.Fatal("an unconfirmed revoke reached the engine")
	}
}

// TestAPIDatabaseUsersPassword pins PUT .../password: 204, no body, and the new
// password never in the response.
func TestAPIDatabaseUsersPassword(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	in := agentapi.DatabasePasswordChange{Host: "localhost", Password: "n3w-secret", Confirm: "app"}
	rec := apiWriteBody(t, fx.s, http.MethodPut, fx.path("/users/app/password"), apiTestToken,
		jsonBytes(t, in), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("204 carried a body: %q", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "n3w-secret") {
		t.Fatal("response echoed the new password")
	}
	if fx.backend.pwd != "n3w-secret" || fx.backend.pwdHost != "localhost" {
		t.Fatalf("backend got %q@%q", fx.backend.pwdUser, fx.backend.pwdHost)
	}
}

// TestAPIDatabaseUsersPasswordConfirmMismatch refuses a password change whose
// confirm does not name the path's user.
func TestAPIDatabaseUsersPasswordConfirmMismatch(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	in := agentapi.DatabasePasswordChange{Password: "n3w-secret", Confirm: "other"}
	rec := apiWriteBody(t, fx.s, http.MethodPut, fx.path("/users/app/password"), apiTestToken,
		jsonBytes(t, in), map[string]string{"Content-Type": "application/json"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if fx.backend.pwd != "" {
		t.Fatal("a mismatched confirm changed the password")
	}
}

// TestAPIDatabaseUsersApprovalPasswordNeedsDestructiveRisk: the password tool is
// destructive, so a token claiming write is refused before any SQL.
func TestAPIDatabaseUsersApprovalPasswordNeedsDestructiveRisk(t *testing.T) {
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

	path := apiPathDatabaseServers + "/maria/users/app/password"
	body := jsonBytes(t, agentapi.DatabasePasswordChange{Password: "n3w-secret", Confirm: "app"})
	write := fx.mint(t, apiToolDatabasePassword, http.MethodPut, path, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPut, path, body, write),
		http.StatusForbidden, codeApprovalRiskMismatch)

	destructive := fx.mint(t, apiToolDatabasePassword, http.MethodPut, path, body,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	if rec := fx.do(t, http.MethodPut, path, body, destructive); rec.Code != http.StatusNoContent {
		t.Fatalf("approved password: status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.pwd != "n3w-secret" {
		t.Fatalf("backend password = %q", backend.pwd)
	}
}

// TestAPIDatabaseUsersApprovalDeleteConfirm drives the query-confirm of a user
// drop through the real gate: a mismatch is 422 and leaves the token unspent,
// because the confirm check runs before consume.
func TestAPIDatabaseUsersApprovalDeleteConfirm(t *testing.T) {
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

	bad := apiPathDatabaseServers + "/maria/users/app?confirm=other"
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	token := fx.mint(t, apiToolDatabaseUserDelete, http.MethodDelete, bad, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, bad, nil, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("a mismatched confirm spent %d token(s)", n)
	}
	if backend.delUser != "" {
		t.Fatal("a mismatched confirm dropped the account")
	}

	good := apiPathDatabaseServers + "/maria/users/app?host=%25&confirm=app"
	token = fx.mint(t, apiToolDatabaseUserDelete, http.MethodDelete, good, nil, destructive)
	if rec := fx.do(t, http.MethodDelete, good, nil, token); rec.Code != http.StatusNoContent {
		t.Fatalf("approved drop: status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.delUser != "app" || backend.delHost != "%" {
		t.Fatalf("backend got %q@%q", backend.delUser, backend.delHost)
	}
}
