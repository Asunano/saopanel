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

func insertManagementServer(t *testing.T, h *harness, id, engine, mode string) {
	t.Helper()
	if err := h.module.servers.UpsertServer(context.Background(), Server{
		ID: id, Engine: engine, Listen: "/run/" + id + ".sock",
		ManagementMode: mode, AppID: id, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server %s: %v", id, err)
	}
}

func TestServerUserRulesReachNoDatabase(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")

	if _, err := h.module.ListServerUsers(context.Background(), "mariadb"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous list code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.CreateServerUser(ctx, "mariadb", CreateServerUserInput{
		User: "app_user", Host: "%", Password: "goodpass123",
	}); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid create without admin secret code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ListServerUsers(ctx, "mariadb"); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid list without admin secret code = %s (%v)", codeOf(err), err)
	}
}

func TestCreateServerUserRefusalsReachNoDatabase(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	cases := []struct {
		name string
		in   CreateServerUserInput
		code string
	}{
		{"protected root", CreateServerUserInput{"root", "%", "goodpass123"}, CodeUserProtected},
		{"protected panel account", CreateServerUserInput{"saopanel", "%", "goodpass123"}, CodeUserProtected},
		{"protected service account", CreateServerUserInput{"mysql", "localhost", "goodpass123"}, CodeUserProtected},
		{"bad user", CreateServerUserInput{"bad'user", "%", "goodpass123"}, CodeUserInvalid},
		{"missing host", CreateServerUserInput{"app_user", "", "goodpass123"}, CodeUserInvalid},
		{"short password", CreateServerUserInput{"app_user", "%", "short"}, CodePasswordInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.module.CreateServerUser(ctx, "mariadb", tc.in); codeOf(err) != tc.code {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.code, err)
			}
		})
	}
}

func TestDeleteServerUserRefusalsReachNoDatabase(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	cases := []struct {
		name, user, host, confirm, code string
	}{
		{"protected root", "root", "%", "root", CodeUserProtected},
		{"protected panel account", "saopanel", "localhost", "saopanel", CodeUserProtected},
		{"protected service account", "mysql", "localhost", "mysql", CodeUserProtected},
		{"bad host", "app_user", "", "app_user", CodeUserInvalid},
		{"wrong confirm", "app_user", "%", "other", CodeConfirmInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.module.DeleteServerUser(ctx, "mariadb", tc.user, tc.host, tc.confirm)
			if codeOf(err) != tc.code {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.code, err)
			}
		})
	}
	if _, err := h.module.DeleteServerUser(ctx, "mariadb", "app_user", "%", "app_user"); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid drop without admin secret code = %s (%v)", codeOf(err), err)
	}
}

func TestServerUserPostgresIgnoresHostAndRejectsSQLite(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "postgresql", enginePostgres, managementManaged)
	insertManagementServer(t, h, "sqlite", engineSQLite, managementManaged)
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.CreateServerUser(ctx, "postgresql", CreateServerUserInput{
		User: "app_role", Host: "%", Password: "goodpass123",
	}); codeOf(err) != CodeSecretMissing {
		t.Fatalf("postgres create code = %s (%v)", codeOf(err), err)
	}
	if got := serverUserHost(enginePostgres, "%"); got != "" {
		t.Fatalf("postgres host = %q", got)
	}
	if got := serverUserHost(engineMySQL, " % "); got != "%" {
		t.Fatalf("mysql host = %q", got)
	}
	if _, err := h.module.CreateServerUser(ctx, "postgresql", CreateServerUserInput{
		User: "postgres", Password: "goodpass123",
	}); codeOf(err) != CodeUserProtected {
		t.Fatalf("postgres protected create code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.DeleteServerUser(ctx, "postgresql", "postgres", "", "postgres"); codeOf(err) != CodeUserProtected {
		t.Fatalf("postgres protected drop code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.ListServerUsers(ctx, "sqlite"); codeOf(err) != CodeEngine {
		t.Fatalf("sqlite list code = %s (%v)", codeOf(err), err)
	}
}

func TestReadOnlyServerRejectsUserWrites(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "readonly", engineMySQL, managementReadonly)
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.CreateServerUser(ctx, "readonly", CreateServerUserInput{
		User: "app_user", Host: "%", Password: "goodpass123",
	}); codeOf(err) != CodeServerMode {
		t.Fatalf("create code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.DeleteServerUser(ctx, "readonly", "app_user", "%", "app_user"); codeOf(err) != CodeServerMode {
		t.Fatalf("drop code = %s (%v)", codeOf(err), err)
	}
}

func TestServerUserHTTP(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	srv := newAdminServer(t, h)

	for _, tc := range []struct {
		method, path, body, code string
		status                   int
	}{
		{http.MethodGet, "/servers/mariadb/users", "", CodeSecretMissing, http.StatusServiceUnavailable},
		{http.MethodPost, "/servers/mariadb/users",
			`{"user":"root","host":"%","password":"goodpass123"}`, CodeUserProtected, http.StatusForbidden},
		{http.MethodPost, "/servers/mariadb/users",
			`{"user":"app_user","host":"%","password":"short"}`, CodePasswordInvalid, http.StatusUnprocessableEntity},
		{http.MethodDelete, "/servers/mariadb/users/root?host=%25&confirm=root", "",
			CodeUserProtected, http.StatusForbidden},
		{http.MethodDelete, "/servers/mariadb/users/app_user?host=%25&confirm=other", "",
			CodeConfirmInvalid, http.StatusUnprocessableEntity},
	} {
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
