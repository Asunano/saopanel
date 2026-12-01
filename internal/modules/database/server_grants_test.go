package database

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

func TestServerGrantGatesReachNoDatabase(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	insertManagementServer(t, h, "postgresql", enginePostgres, managementManaged)
	insertManagementServer(t, h, "readonly", engineMySQL, managementReadonly)
	insertManagementServer(t, h, "sqlite", engineSQLite, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	okInput := ServerGrantInput{
		Host: "%", Database: "appdb", Privileges: []string{"SELECT"},
	}

	if err := h.module.GrantServerUser(context.Background(), "mariadb", "app_user", okInput); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous grant code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ServerUserGrants(context.Background(), "mariadb", "app_user", "%", ""); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous grant list code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.GrantServerUser(ctx, "mariadb", "root", okInput); codeOf(err) != CodeUserProtected {
		t.Fatalf("protected grant code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ServerUserGrants(ctx, "mariadb", "root", "%", ""); codeOf(err) != CodeUserProtected {
		t.Fatalf("protected grant list code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.GrantServerUser(ctx, "readonly", "app_user", okInput); codeOf(err) != CodeServerMode {
		t.Fatalf("read-only grant code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ServerUserGrants(ctx, "readonly", "app_user", "%", ""); codeOf(err) != CodeServerMode {
		t.Fatalf("read-only grant list code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.GrantServerUser(ctx, "sqlite", "app_user", okInput); codeOf(err) != CodeEngine {
		t.Fatalf("sqlite grant code = %s (%v)", codeOf(err), err)
	}
	revoke := okInput
	revoke.Confirm = "app_user"
	if err := h.module.RevokeServerUser(ctx, "mariadb", "root", revoke); codeOf(err) != CodeUserProtected {
		t.Fatalf("protected revoke code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.RevokeServerUser(ctx, "readonly", "app_user", revoke); codeOf(err) != CodeServerMode {
		t.Fatalf("read-only revoke code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.GrantServerUser(ctx, "mariadb", "app_user", okInput); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid mysql grant without credential code = %s (%v)", codeOf(err), err)
	}
	pg := okInput
	if err := h.module.GrantServerUser(ctx, "postgresql", "app_role", pg); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid postgres grant without credential code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ServerUserGrants(ctx, "postgresql", "app_role", "", ""); codeOf(err) != CodeGrantDatabaseRequired {
		t.Fatalf("postgres list without database code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ServerUserGrants(ctx, "mariadb", "app_user", "%", ""); codeOf(err) != CodeSecretMissing {
		t.Fatalf("mysql list without credential code = %s (%v)", codeOf(err), err)
	}
}

func TestServerGrantValidationRefusesInjectionShapes(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	insertManagementServer(t, h, "postgresql", enginePostgres, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	cases := []struct {
		name, server, user string
		in                 ServerGrantInput
		code               string
	}{
		{"database injection", "mariadb", "app_user", ServerGrantInput{
			Host: "%", Database: "appdb; DROP DATABASE mysql", Privileges: []string{"SELECT"},
		}, CodeCatalogInvalid},
		{"system database", "mariadb", "app_user", ServerGrantInput{
			Host: "%", Database: "mysql", Privileges: []string{"SELECT"},
		}, CodeCatalogInvalid},
		{"privilege injection", "mariadb", "app_user", ServerGrantInput{
			Host: "%", Database: "appdb", Privileges: []string{"SELECT; DROP DATABASE mysql"},
		}, CodeGrantInvalid},
		{"mysql table injection", "mariadb", "app_user", ServerGrantInput{
			Host: "%", Database: "appdb", Table: "orders; DROP TABLE users",
			Privileges: []string{"SELECT"},
		}, CodeGrantInvalid},
		{"postgres schema injection", "postgresql", "app_role", ServerGrantInput{
			Host: "", Database: "appdb", Schema: `public"; DROP SCHEMA public; --`,
			Privileges: []string{"SELECT"},
		}, CodeGrantInvalid},
		{"postgres table injection", "postgresql", "app_role", ServerGrantInput{
			Host: "", Database: "appdb", Table: `x"; DROP TABLE y; --`,
			Privileges: []string{"SELECT"},
		}, CodeGrantInvalid},
		{"postgres system schema", "postgresql", "app_role", ServerGrantInput{
			Host: "", Database: "appdb", Schema: "pg_catalog",
			Privileges: []string{"SELECT"},
		}, CodeGrantInvalid},
		{"bad user", "mariadb", "bad'user", ServerGrantInput{
			Host: "%", Database: "appdb", Privileges: []string{"SELECT"},
		}, CodeUserInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := h.module.GrantServerUser(ctx, tc.server, tc.user, tc.in); codeOf(err) != tc.code {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.code, err)
			}
		})
	}
}

func TestServerRevokeRequiresTypedConfirmation(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	in := ServerGrantInput{
		Host: "%", Database: "appdb", Privileges: []string{"SELECT"},
		Confirm: "other",
	}
	if err := h.module.RevokeServerUser(ctx, "mariadb", "app_user", in); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("revoke confirm code = %s (%v)", codeOf(err), err)
	}
	in.Confirm = "app_user"
	if err := h.module.RevokeServerUser(ctx, "mariadb", "app_user", in); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid revoke without credential code = %s (%v)", codeOf(err), err)
	}
}

func TestServerPasswordRules(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	insertManagementServer(t, h, "readonly", engineMySQL, managementReadonly)
	insertManagementServer(t, h, "sqlite", engineSQLite, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	if err := h.module.SetServerUserPassword(context.Background(), "mariadb", "app_user", "%", "goodpass123", "app_user"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "mariadb", "root", "%", "goodpass123", "root"); codeOf(err) != CodeUserProtected {
		t.Fatalf("protected password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "readonly", "app_user", "%", "goodpass123", "app_user"); codeOf(err) != CodeServerMode {
		t.Fatalf("read-only password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "sqlite", "app_user", "%", "goodpass123", "app_user"); codeOf(err) != CodeEngine {
		t.Fatalf("sqlite password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "mariadb", "app_user", "%", "goodpass123", "other"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("confirm password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "mariadb", "app_user", "%", "short", "app_user"); codeOf(err) != CodePasswordInvalid {
		t.Fatalf("short password code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "mariadb", "app_user", "%", "goodpass123", "app_user"); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid password without credential code = %s (%v)", codeOf(err), err)
	}
}

func TestServerGrantSQLShapes(t *testing.T) {
	if got, want := mysqlGrantSQL("GRANT", "app_user", "%", "appdb.*", []string{"INSERT", "SELECT"}),
		"GRANT INSERT, SELECT ON `appdb`.* TO 'app_user'@'%'"; got != want {
		t.Fatalf("mysql grant = %q, want %q", got, want)
	}
	if got, want := mysqlGrantSQL("REVOKE", "app_user", "localhost", "appdb.orders", []string{"SELECT"}),
		"REVOKE SELECT ON `appdb`.`orders` FROM 'app_user'@'localhost'"; got != want {
		t.Fatalf("mysql revoke = %q, want %q", got, want)
	}
	scope := grantScope{Schema: "public", All: true}
	if got, want := pgGrantSQL("GRANT", scope, "app_role", []string{"SELECT", "UPDATE"}),
		`GRANT SELECT, UPDATE ON ALL TABLES IN SCHEMA "public" TO "app_role"`; got != want {
		t.Fatalf("postgres grant = %q, want %q", got, want)
	}
	if got, want := pgGrantSQL("REVOKE", scope, "app_role", []string{"SELECT"}),
		`REVOKE SELECT ON ALL TABLES IN SCHEMA "public" FROM "app_role"`; got != want {
		t.Fatalf("postgres revoke = %q, want %q", got, want)
	}
	if got, want := pgDefaultPrivilegesSQL("GRANT", "public", "app_role", []string{"SELECT"}),
		`ALTER DEFAULT PRIVILEGES IN SCHEMA "public" GRANT SELECT ON TABLES TO "app_role"`; got != want {
		t.Fatalf("postgres default grant = %q, want %q", got, want)
	}
	if got, want := pgDefaultPrivilegesSQL("REVOKE", "public", "app_role", []string{"SELECT"}),
		`ALTER DEFAULT PRIVILEGES IN SCHEMA "public" REVOKE SELECT ON TABLES FROM "app_role"`; got != want {
		t.Fatalf("postgres default revoke = %q, want %q", got, want)
	}

	mysqlTarget := serverGrantTarget{
		server: Server{Engine: engineMySQL}, user: "app_user", host: "%",
		database: "appdb", privileges: []string{"SELECT"},
	}
	if stmts := serverGrantStatements(mysqlTarget, false); len(stmts) != 1 ||
		stmts[0] != "GRANT SELECT ON `appdb`.* TO 'app_user'@'%'" {
		t.Fatalf("mysql statement set = %#v", stmts)
	}
	pgTarget := serverGrantTarget{
		server: Server{Engine: enginePostgres}, user: "app_role",
		database: "appdb", schema: "public", privileges: []string{"SELECT"},
	}
	stmts := serverGrantStatements(pgTarget, false)
	if len(stmts) != 2 ||
		stmts[0] != `GRANT SELECT ON ALL TABLES IN SCHEMA "public" TO "app_role"` ||
		stmts[1] != `ALTER DEFAULT PRIVILEGES IN SCHEMA "public" GRANT SELECT ON TABLES TO "app_role"` {
		t.Fatalf("postgres statement set = %#v", stmts)
	}
	pgTarget.table = "orders"
	if stmts = serverGrantStatements(pgTarget, true); len(stmts) != 1 ||
		stmts[0] != `REVOKE SELECT ON TABLE "public"."orders" FROM "app_role"` {
		t.Fatalf("postgres table statement set = %#v", stmts)
	}
}

func TestServerGrantScopeDefaults(t *testing.T) {
	schema, table, err := prepareGrantObjectScope(enginePostgres, "appdb", "", "")
	if err != nil || schema != "public" || table != "" {
		t.Fatalf("postgres default scope = %q %q %v", schema, table, err)
	}
	if _, _, err := prepareGrantObjectScope(engineMySQL, "appdb", "other", ""); codeOf(err) != CodeGrantInvalid {
		t.Fatalf("mysql schema mismatch = %v", err)
	}
	if _, err := prepareGrantDatabase(enginePostgres, "", true); codeOf(err) != CodeGrantDatabaseRequired {
		t.Fatalf("required database = %v", err)
	}
	if _, err := prepareGrantDatabase(enginePostgres, "template0", true); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system database = %v", err)
	}
}

func TestServerGrantHTTP(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	insertManagementServer(t, h, "postgresql", enginePostgres, managementManaged)
	srv := newAdminServer(t, h)

	cases := []struct {
		method, path, body, code string
		status                   int
	}{
		{http.MethodGet, "/servers/mariadb/users/root/grants?host=%25", "",
			CodeUserProtected, http.StatusForbidden},
		{http.MethodGet, "/servers/postgresql/users/app_role/grants", "",
			CodeGrantDatabaseRequired, http.StatusUnprocessableEntity},
		{http.MethodPost, "/servers/mariadb/users/app_user/grants",
			`{"host":"%","database":"appdb","privileges":["SELECT; DROP"]}`,
			CodeGrantInvalid, http.StatusUnprocessableEntity},
		{http.MethodDelete, "/servers/mariadb/users/app_user/grants",
			`{"host":"%","database":"appdb","privileges":["SELECT"],"confirm":"other"}`,
			CodeConfirmInvalid, http.StatusUnprocessableEntity},
		{http.MethodPost, "/servers/mariadb/users/app_user/password",
			`{"host":"%","password":"goodpass123","confirm":"other"}`,
			CodeConfirmInvalid, http.StatusUnprocessableEntity},
		{http.MethodPost, "/servers/mariadb/users/root/password",
			`{"host":"%","password":"goodpass123","confirm":"root"}`,
			CodeUserProtected, http.StatusForbidden},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s %s status = %d, body = %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		var failure apiErrorBody
		if err := json.NewDecoder(rec.Body).Decode(&failure); err != nil {
			t.Fatalf("%s %s decode: %v", tc.method, tc.path, err)
		}
		if failure.Error.Code != tc.code {
			t.Fatalf("%s %s code = %s, want %s", tc.method, tc.path, failure.Error.Code, tc.code)
		}
	}
}

func TestServerGrantHTTPRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/servers/mariadb/users/app_user/grants?host=%25"},
		{http.MethodPost, "/servers/mariadb/users/app_user/grants"},
		{http.MethodDelete, "/servers/mariadb/users/app_user/grants"},
		{http.MethodPost, "/servers/mariadb/users/app_user/password"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		h.module.HTTP().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeAdminRequired) {
			t.Fatalf("%s %s response = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestServerPasswordHTTPNeverEchoesSecret(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.module.HTTP().ServeHTTP(w, r.WithContext(approval.WithRole(r.Context(), "admin")))
	})
	body := `{"host":"%","password":"goodpass123","confirm":"app_user"}`
	req := httptest.NewRequest(http.MethodPost,
		"/servers/mariadb/users/app_user/password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "goodpass123") {
		t.Fatal("password leaked in the response")
	}
}
