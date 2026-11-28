package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

// These tests use real MySQL/Postgres containers when the operator provides
// DSNs. They are skipped in the normal unit-test pass so `go test ./...` stays
// runnable on a machine without database containers.
func TestRemoteMySQLIntegration(t *testing.T) {
	ro := os.Getenv("SAOPANEL_TEST_MYSQL_RO_DSN")
	rw := os.Getenv("SAOPANEL_TEST_MYSQL_RW_DSN")
	if ro == "" || rw == "" {
		t.Skip("SAOPANEL_TEST_MYSQL_RO_DSN / SAOPANEL_TEST_MYSQL_RW_DSN not set")
	}
	testRemoteIntegration(t, engineMySQL, ro, rw)
}

func TestRemotePostgresIntegration(t *testing.T) {
	ro := os.Getenv("SAOPANEL_TEST_POSTGRES_RO_DSN")
	rw := os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN")
	if ro == "" || rw == "" {
		t.Skip("SAOPANEL_TEST_POSTGRES_RO_DSN / SAOPANEL_TEST_POSTGRES_RW_DSN not set")
	}
	testRemoteIntegration(t, enginePostgres, ro, rw)
}

func TestRemoteManagementIntegration(t *testing.T) {
	testRemoteManagement(t, engineMySQL,
		os.Getenv("SAOPANEL_TEST_MYSQL_RO_DSN"), os.Getenv("SAOPANEL_TEST_MYSQL_RW_DSN"))
	testRemoteManagement(t, enginePostgres,
		os.Getenv("SAOPANEL_TEST_POSTGRES_RO_DSN"), os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN"))
}

func testRemoteManagement(t *testing.T, engine, roDSN, adminDSN string) {
	t.Helper()
	if roDSN == "" || adminDSN == "" {
		t.Skip("remote management DSNs not set")
	}
	h := newHarness(t)
	src, err := h.module.RegisterSource(context.Background(), RegisterInput{
		ID: engine + "-manage", Engine: engine, DSN: roDSN,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	ctx := approval.WithRole(context.Background(), "admin")
	src, err = h.module.EnableManagement(ctx, src.ID, adminDSN, src.ID)
	if err != nil {
		t.Fatalf("enable management: %v", err)
	}
	if !src.ManagementEnabled || !src.HasAdminSecret {
		t.Fatalf("management source = %+v", src)
	}
	adminPath, _ := h.module.adminSecretPath(src.ID)
	info, err := os.Stat(adminPath)
	if err != nil {
		t.Fatalf("admin secret stat = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("admin secret mode = %o", info.Mode().Perm())
	}
	infoPayload, err := h.module.Management(ctx, src.ID)
	if err != nil || !infoPayload.AdminCredentialRequired || !infoPayload.Supported {
		t.Fatalf("management info = %+v err=%v", infoPayload, err)
	}
	src, err = h.module.DisableManagement(ctx, src.ID)
	if err != nil {
		t.Fatalf("disable management: %v", err)
	}
	if src.ManagementEnabled || src.HasAdminSecret {
		t.Fatalf("management not disabled: %+v", src)
	}
	if _, err := os.Stat(adminPath); !os.IsNotExist(err) {
		t.Fatalf("admin secret remains: %v", err)
	}
}

func testRemoteIntegration(t *testing.T, engine, roDSN, rwDSN string) {
	t.Helper()
	h := newHarness(t)
	src, secretPath := registerRemoteForTest(t, h, engine, roDSN, rwDSN)
	assertRemoteSchema(t, h, src)
	assertRemoteQueries(t, h, src)
	assertRemoteWriteGuard(t, h, src, engine)
	assertRemoteTimeout(t, h, src, engine)
	assertRemoteUnregister(t, h, src, secretPath)
}

func registerRemoteForTest(t *testing.T, h *harness, engine, roDSN, rwDSN string) (Source, string) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.module.RegisterSource(ctx, RegisterInput{
		ID: engine + "-rw", Engine: engine, DSN: rwDSN,
	}); codeOf(err) != CodePermission {
		t.Fatalf("write account registration: code=%s err=%v", codeOf(err), err)
	}
	src, err := h.module.RegisterSource(ctx, RegisterInput{
		ID: engine, Engine: engine, DisplayName: strings.ToUpper(engine), DSN: roDSN,
	})
	if err != nil {
		t.Fatalf("register read-only source: %v", err)
	}
	if !src.ReadOnly || !src.HasSecret || src.QueryEnabled {
		t.Fatalf("source = %+v", src)
	}
	if !strings.Contains(src.DSNRedacted, "***") && !strings.Contains(src.DSNRedacted, "REDACTED") {
		t.Fatalf("dsn_redacted = %q", src.DSNRedacted)
	}
	secretPath, err := h.module.secretPath(src.ID)
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	info, err := os.Stat(secretPath)
	if err != nil {
		t.Fatalf("secret stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %o", info.Mode().Perm())
	}
	if got, err := os.ReadFile(secretPath); err != nil || len(got) == 0 {
		t.Fatalf("secret read: %v", err)
	}
	return src, secretPath
}

func assertRemoteSchema(t *testing.T, h *harness, src Source) {
	t.Helper()
	ctx := context.Background()
	schema, err := h.module.Schema(ctx, src.ID)
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	if len(schema.Tables) == 0 {
		t.Fatal("schema returned no tables")
	}
	var users Table
	for _, table := range schema.Tables {
		if table.Name == "users" {
			users = table
			break
		}
	}
	if users.Name == "" || len(users.Columns) == 0 || len(users.Indexes) == 0 || !users.Columns[0].PK {
		t.Fatalf("users schema = %+v", users)
	}
}

func assertRemoteQueries(t *testing.T, h *harness, src Source) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.module.Query(ctx, src.ID, "SELECT 1"); codeOf(err) != CodeQueryDisabled {
		t.Fatalf("query before enable: %v", err)
	}
	if _, err := h.module.SetQueryEnabled(ctx, src.ID, true); err != nil {
		t.Fatalf("enable query: %v", err)
	}
	res, err := h.module.Query(ctx, src.ID, "SELECT password, token FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("query users: %v", err)
	}
	if len(res.Rows) == 0 || res.Rows[0]["password"] != "[redacted]" || res.Rows[0]["token"] != "[redacted]" {
		t.Fatalf("redaction = %+v", res)
	}
	preview, err := h.module.Preview(ctx, src.ID, PreviewInput{Table: "users"})
	if err != nil {
		t.Fatalf("preview users: %v", err)
	}
	if len(preview.Rows) == 0 || preview.Rows[0]["password"] != "[redacted]" {
		t.Fatalf("preview redaction = %+v", preview)
	}
}

func assertRemoteWriteGuard(t *testing.T, h *harness, src Source, engine string) {
	t.Helper()
	ctx := context.Background()
	for _, sqlText := range []string{
		"INSERT INTO notes(body) VALUES ('x')",
		"UPDATE users SET name = 'x'",
		"CREATE TABLE should_not_exist (id int)",
		"DROP TABLE notes",
	} {
		if _, err := h.module.Query(ctx, src.ID, sqlText); codeOf(err) != CodeReadOnly {
			t.Fatalf("%q: code=%s err=%v", sqlText, codeOf(err), err)
		}
	}
	if _, err := h.module.Query(ctx, src.ID, "SELECT 1; SELECT 2"); codeOf(err) != CodeQueryDenied {
		t.Fatalf("multi statement: %v", err)
	}
	s, err := h.module.openRemoteSource(ctx, src)
	if err != nil {
		t.Fatalf("open remote session: %v", err)
	}
	_, writeErr := s.conn.ExecContext(ctx, "INSERT INTO notes(body) VALUES ('direct')")
	s.Close()
	if code := codeOf(remoteError(engine, writeErr)); code != CodeReadOnly && code != CodePermission {
		t.Fatalf("driver-level write: code=%s err=%v", code, writeErr)
	}
}

func assertRemoteTimeout(t *testing.T, h *harness, src Source, engine string) {
	t.Helper()
	ctx := context.Background()
	slowSQL := "SELECT COUNT(*) FROM information_schema.columns a CROSS JOIN information_schema.columns b CROSS JOIN information_schema.columns c"
	if engine == enginePostgres {
		slowSQL = "SELECT pg_sleep(10)"
	}
	if _, err := h.module.Query(ctx, src.ID, slowSQL); codeOf(err) != CodeTimeout {
		t.Fatalf("timeout: code=%s err=%v", codeOf(err), err)
	}
}

func assertRemoteUnregister(t *testing.T, h *harness, src Source, secretPath string) {
	t.Helper()
	ctx := context.Background()
	if err := h.module.Unregister(ctx, src.ID); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	if _, err := os.Stat(filepath.Clean(secretPath)); err != nil {
		t.Fatalf("secret removed by soft delete: %v", err)
	}
	if err := h.module.PurgeTrash(ctx, src.ID, src.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if _, err := os.Stat(filepath.Clean(secretPath)); !os.IsNotExist(err) {
		t.Fatalf("secret still exists after purge: %v", err)
	}
}
