package database

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

const (
	adoptMySQLDSN    = "mysql://adopt_admin:adopt-secret-123@127.0.0.1:3306/appdb"
	adoptMySQLDSN2   = "mysql://adopt_admin:adopt-secret-456@127.0.0.1:3306/appdb"
	adoptMySQLDead   = "mysql://adopt_admin:adopt-secret-123@127.0.0.1:1/appdb"
	adoptPostgresDSN = "postgres://adopt_admin:adopt-secret-123@127.0.0.1:5432/appdb?sslmode=disable"
)

func adoptInput(id, engine, mode, dsn string) AdoptServerInput {
	return AdoptServerInput{
		ID: id, Engine: engine, DSN: dsn, ManagementMode: mode, Confirm: id,
	}
}

func allowAdoption(h *harness, calls *int) {
	h.module.verifyAdminDSN = func(context.Context, remoteSpec) error {
		if calls != nil {
			*calls = *calls + 1
		}
		return nil
	}
}

func denyAdoption(h *harness, err error) {
	h.module.verifyAdminDSN = func(context.Context, remoteSpec) error { return err }
}

func readAdoptedSecret(t *testing.T, h *harness, id string) string {
	t.Helper()
	path, err := h.module.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read secret: %v", err)
	}
	return string(raw)
}

func TestAdoptServerInputRules(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	calls := 0
	allowAdoption(h, &calls)
	cases := []struct {
		name string
		in   AdoptServerInput
		code string
	}{
		{"invalid id", adoptInput("Bad ID", engineMySQL, managementAdopted, adoptMySQLDSN), CodePathInvalid},
		{"invalid engine", adoptInput("enginebad", engineSQLite, managementAdopted, adoptMySQLDSN), CodeEngine},
		{"invalid mode", adoptInput("modebad", engineMySQL, managementManaged, adoptMySQLDSN), CodeServerAdoptInvalid},
		{"confirm mismatch", func() AdoptServerInput {
			in := adoptInput("confirmbad", engineMySQL, managementAdopted, adoptMySQLDSN)
			in.Confirm = "other"
			return in
		}(), CodeConfirmInvalid},
		{"invalid dsn", adoptInput("dsnbad", engineMySQL, managementAdopted, "not-a-dsn"), CodeDSNInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.module.AdoptServer(ctx, tc.in); codeOf(err) != tc.code {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.code, err)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("credential verifier ran for rejected input: %d", calls)
	}
	if _, err := h.module.AdoptServer(context.Background(),
		adoptInput("anonymous", engineMySQL, managementAdopted, adoptMySQLDSN)); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous code = %s (%v)", codeOf(err), err)
	}
	for _, id := range []string{"enginebad", "modebad", "confirmbad", "dsnbad", "anonymous"} {
		if serverSecretFileExists(t, h, id) {
			t.Fatalf("%s wrote a secret despite rejection", id)
		}
		if _, err := h.module.servers.GetServer(ctx, id); codeOf(err) != CodeServerNotFound {
			t.Fatalf("%s was persisted: %v", id, err)
		}
	}
}

func TestAdoptServerVerificationFailureWritesNothing(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	denyAdoption(h, coded(CodeUnreachable, "connection refused"))
	in := adoptInput("unreachable", engineMySQL, managementAdopted, adoptMySQLDSN)
	if _, err := h.module.AdoptServer(ctx, in); codeOf(err) != CodeUnreachable {
		t.Fatalf("code = %s (%v)", codeOf(err), err)
	}
	if serverSecretFileExists(t, h, in.ID) {
		t.Fatal("failed verification wrote a secret")
	}
	if _, err := h.module.servers.GetServer(ctx, in.ID); codeOf(err) != CodeServerNotFound {
		t.Fatalf("failed verification persisted a server: %v", err)
	}
}

func TestAdoptServerSuccessWritesSecretWithoutDSNInJSON(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	calls := 0
	allowAdoption(h, &calls)
	srv, err := h.module.AdoptServer(ctx,
		adoptInput("adopted", engineMySQL, managementAdopted, adoptMySQLDSN))
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if calls != 1 || srv.Engine != engineMySQL || srv.ManagementMode != managementAdopted ||
		srv.AuthMode != authModeSecret || !srv.HasAdminSecret || srv.Listen != "127.0.0.1:3306" {
		t.Fatalf("server = %+v calls=%d", srv, calls)
	}
	spec, err := parseAdminDSN(engineMySQL, adoptMySQLDSN)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	if got := readAdoptedSecret(t, h, srv.ID); got != spec.secretDSN {
		t.Fatalf("stored secret = %q, want canonical dsn", got)
	}
	path, _ := h.module.secretPathWithSuffix(srv.ID, serverAdminSecretSuffix)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat secret: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %o, want 600", info.Mode().Perm())
	}
	raw, _ := json.Marshal(srv)
	if strings.Contains(string(raw), "adopt-secret-123") || strings.Contains(string(raw), "mysql://") {
		t.Fatalf("server JSON leaked the dsn: %s", raw)
	}
}

func TestAdoptPostgresServer(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	allowAdoption(h, nil)
	srv, err := h.module.AdoptServer(ctx,
		adoptInput("pgadopted", enginePostgres, managementAdopted, adoptPostgresDSN))
	if err != nil {
		t.Fatalf("adopt postgres: %v", err)
	}
	if srv.Engine != enginePostgres || srv.Listen != "127.0.0.1:5432" || !srv.HasAdminSecret {
		t.Fatalf("server = %+v", srv)
	}
}

func TestAdoptServerRejectsManagedAndModeChanges(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	allowAdoption(h, nil)
	insertManagementServer(t, h, "managed", engineMySQL, managementManaged)
	if _, err := h.module.AdoptServer(ctx,
		adoptInput("managed", engineMySQL, managementAdopted, adoptMySQLDSN)); codeOf(err) != CodeServerConflict {
		t.Fatalf("managed conflict code = %s (%v)", codeOf(err), err)
	}
	if serverSecretFileExists(t, h, "managed") {
		t.Fatal("managed conflict wrote a secret")
	}
	base := adoptInput("readopt", engineMySQL, managementAdopted, adoptMySQLDSN)
	first, err := h.module.AdoptServer(ctx, base)
	if err != nil {
		t.Fatalf("first adopt: %v", err)
	}
	second, err := h.module.AdoptServer(ctx,
		adoptInput("readopt", engineMySQL, managementAdopted, adoptMySQLDSN2))
	if err != nil {
		t.Fatalf("same-mode refresh: %v", err)
	}
	if !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("refresh changed created_at: %v -> %v", first.CreatedAt, second.CreatedAt)
	}
	spec2, _ := parseAdminDSN(engineMySQL, adoptMySQLDSN2)
	if got := readAdoptedSecret(t, h, "readopt"); got != spec2.secretDSN {
		t.Fatalf("refreshed secret = %q", got)
	}
	if _, err := h.module.AdoptServer(ctx,
		adoptInput("readopt", engineMySQL, managementReadonly, adoptMySQLDSN2)); codeOf(err) != CodeServerConflict {
		t.Fatalf("mode change code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.AdoptServer(ctx,
		adoptInput("readopt", enginePostgres, managementAdopted, adoptPostgresDSN)); codeOf(err) != CodeServerConflict {
		t.Fatalf("engine change code = %s (%v)", codeOf(err), err)
	}
}

func TestAdoptedReadonlyListsButCannotWrite(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	allowAdoption(h, nil)
	if _, err := h.module.AdoptServer(ctx,
		adoptInput("ro", engineMySQL, managementReadonly, adoptMySQLDead)); err != nil {
		t.Fatalf("adopt readonly: %v", err)
	}
	res, err := h.module.ServerDatabases(ctx, "ro")
	if err != nil {
		t.Fatalf("readonly catalog read failed at the mode gate: %v", err)
	}
	if !res.Stale || res.Server.ManagementMode != managementReadonly {
		t.Fatalf("readonly catalog = %+v", res)
	}
	if _, err := h.module.CreateServerDatabase(ctx, "ro", CreateServerDatabaseInput{
		Name: "appdb", Confirm: "appdb",
	}); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly create code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.DeleteServerDatabase(ctx, "ro", "appdb", "appdb"); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly drop database code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.GrantServerUser(ctx, "ro", "app_user", ServerGrantInput{
		Host: "%", Database: "appdb", Privileges: []string{"SELECT"},
	}); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly grant code = %s (%v)", codeOf(err), err)
	}
	if err := h.module.SetServerUserPassword(ctx, "ro", "app_user", "%", "goodpass123", "app_user"); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly password code = %s (%v)", codeOf(err), err)
	}
	if _, err := h.module.DeleteServerUser(ctx, "ro", "app_user", "%", "app_user"); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly drop user code = %s (%v)", codeOf(err), err)
	}
}
