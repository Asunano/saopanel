package database

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"

	"saopanel/internal/core/approval"
)

func TestUserManagementMySQLIntegration(t *testing.T) {
	ro, admin := os.Getenv("SAOPANEL_TEST_MYSQL_RO_DSN"), os.Getenv("SAOPANEL_TEST_MYSQL_RW_DSN")
	if ro == "" || admin == "" {
		t.Skip("MySQL DSNs not set")
	}
	testUserManagement(t, engineMySQL, ro, admin)
}

func TestUserManagementPostgresIntegration(t *testing.T) {
	ro, admin := os.Getenv("SAOPANEL_TEST_POSTGRES_RO_DSN"), os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN")
	if ro == "" || admin == "" {
		t.Skip("Postgres DSNs not set")
	}
	testUserManagement(t, enginePostgres, ro, admin)
}

func testUserManagement(t *testing.T, engine, roDSN, adminDSN string) {
	t.Helper()
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	src, err := h.module.RegisterSource(context.Background(), RegisterInput{
		ID: engine + "-users", Engine: engine, DSN: roDSN,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := h.module.EnableManagement(ctx, src.ID, adminDSN, src.ID); err != nil {
		t.Fatalf("enable management: %v", err)
	}
	h.module.deps.Approvals = &testApprover{nonce: "user-nonce"}
	sink := captureAudit(t)
	createProbeUser(t, engine, adminDSN)
	t.Cleanup(func() { dropProbeUser(engine, adminDSN) })

	testUserListAndGrants(t, h, ctx, src, engine, adminDSN)
	testCatalog(t, h, ctx, src, adminDSN)
	for _, event := range []string{"database.grant", "database.revoke", "database.password", "database.create_database"} {
		if !sink.has(event) {
			t.Fatalf("missing audit event %s", event)
		}
	}
}

func testUserListAndGrants(t *testing.T, h *harness, ctx context.Context, src Source, engine, adminDSN string) {
	t.Helper()
	users, err := h.module.ListUsers(ctx, src.ID)
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	if !hasUser(users.Users, "m4probe") {
		t.Fatalf("probe user missing: %+v", users.Users)
	}
	grants, err := h.module.UserGrants(ctx, src.ID, "m4probe", probeHost(engine))
	if err != nil {
		t.Fatalf("grants: %v", err)
	}
	if len(grants.Grants) != 0 {
		t.Fatalf("probe already has grants: %+v", grants.Grants)
	}
	in := GrantInput{
		User: "m4probe", Host: probeHost(engine), Scope: probeScope(engine, src.Database),
		Privileges: []string{"SELECT"}, Confirm: "m4probe",
	}
	nonce, err := h.module.GrantApproval(ctx, src.ID, in, false)
	if err != nil {
		t.Fatalf("grant approval: %v", err)
	}
	if err := h.module.ApplyGrant(ctx, src.ID, in, nonce, false); err != nil {
		t.Fatalf("grant: %v", err)
	}
	probeQuery(t, engine, adminDSN, "oldpass123", probeNotesQuery(engine, src.Database), true)
	if grants, err = h.module.UserGrants(ctx, src.ID, "m4probe", probeHost(engine)); err != nil || len(grants.Grants) == 0 {
		t.Fatalf("grants after grant = %+v err=%v", grants, err)
	}
	nonce, err = h.module.GrantApproval(ctx, src.ID, in, true)
	if err != nil {
		t.Fatalf("revoke approval: %v", err)
	}
	if err := h.module.ApplyGrant(ctx, src.ID, in, nonce, true); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	probeQuery(t, engine, adminDSN, "oldpass123", probeNotesQuery(engine, src.Database), false)

	nonce, err = h.module.PasswordApproval(ctx, src.ID, "m4probe", probeHost(engine), "m4probe")
	if err != nil {
		t.Fatalf("password approval: %v", err)
	}
	if err := h.module.SetPassword(ctx, src.ID, "m4probe", probeHost(engine), "newpass12345", nonce); err != nil {
		t.Fatalf("set password: %v", err)
	}
	probeQuery(t, engine, adminDSN, "newpass12345", "SELECT 1", true)
	probeQuery(t, engine, adminDSN, "oldpass123", "SELECT 1", false)
}

func testCatalog(t *testing.T, h *harness, ctx context.Context, src Source, adminDSN string) {
	t.Helper()
	cat, err := h.module.ListCatalog(ctx, src.ID)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if !hasCatalog(cat.Databases, src.Database) {
		t.Fatalf("source database missing from catalog: %+v", cat.Databases)
	}
	const probeDB = "m4_probe_db"
	dropProbeDatabase(t, src.Engine, adminDSN)
	nonce, err := h.module.CatalogApproval(ctx, src.ID, probeDB, probeDB)
	if err != nil {
		t.Fatalf("create approval: %v", err)
	}
	if err := h.module.CreateCatalog(ctx, src.ID, probeDB, nonce); err != nil {
		t.Fatalf("create database: %v", err)
	}
	if cat, err = h.module.ListCatalog(ctx, src.ID); err != nil || !hasCatalog(cat.Databases, probeDB) {
		t.Fatalf("probe database missing: %+v err=%v", cat.Databases, err)
	}
	nonce, err = h.module.DropCatalogApproval(ctx, src.ID, probeDB, probeDB)
	if err != nil {
		t.Fatalf("drop approval: %v", err)
	}
	if err := h.module.DropCatalog(ctx, src.ID, probeDB, nonce); err != nil {
		t.Fatalf("drop database: %v", err)
	}
	if _, err := h.module.DropCatalogApproval(ctx, src.ID, src.Database, src.Database); codeOf(err) != CodePermission {
		t.Fatalf("source drop err = %v", err)
	}
	system := "mysql"
	if src.Engine == enginePostgres {
		system = "postgres"
	}
	if _, err := h.module.DropCatalogApproval(ctx, src.ID, system, system); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system drop err = %v", err)
	}
}

func createProbeUser(t *testing.T, engine, adminDSN string) {
	t.Helper()
	stmt := "CREATE USER 'm4probe'@'%' IDENTIFIED BY 'oldpass123'"
	if engine == enginePostgres {
		stmt = "CREATE ROLE m4probe LOGIN PASSWORD 'oldpass123'"
	}
	dropProbeUser(engine, adminDSN)
	adminExec(t, engine, adminDSN, stmt)
}

func dropProbeDatabase(t *testing.T, engine, adminDSN string) {
	t.Helper()
	adminExec(t, engine, adminDSN, "DROP DATABASE IF EXISTS m4_probe_db")
}

func dropProbeUser(engine, adminDSN string) {
	stmt := "DROP USER IF EXISTS 'm4probe'@'%'"
	if engine == enginePostgres {
		stmt = "DROP ROLE IF EXISTS m4probe"
	}
	spec, err := parseRemoteDSN(engine, adminDSN)
	if err != nil {
		return
	}
	s, err := openAdminSpec(context.Background(), spec)
	if err != nil {
		return
	}
	defer s.Close()
	_, _ = s.conn.ExecContext(context.Background(), stmt)
}

func adminExec(t *testing.T, engine, adminDSN, stmt string) {
	t.Helper()
	spec, err := parseRemoteDSN(engine, adminDSN)
	if err != nil {
		t.Fatalf("admin dsn: %v", err)
	}
	s, err := openAdminSpec(context.Background(), spec)
	if err != nil {
		t.Fatalf("admin session: %v", err)
	}
	defer s.Close()
	if _, err := s.conn.ExecContext(context.Background(), stmt); err != nil {
		t.Fatalf("admin exec %q: %v", stmt, err)
	}
}

func probeQuery(t *testing.T, engine, adminDSN, password, query string, want bool) {
	t.Helper()
	dsn := probeDSN(t, engine, adminDSN, password)
	driver := engine
	if engine == enginePostgres {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatalf("probe open: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var n int
	err = db.QueryRowContext(ctx, query).Scan(&n)
	if want && err != nil {
		t.Fatalf("probe query %q: %v", query, err)
	}
	if !want && err == nil {
		t.Fatalf("probe query %q unexpectedly succeeded", query)
	}
}

func probeDSN(t *testing.T, engine, adminDSN, password string) string {
	t.Helper()
	if engine == engineMySQL {
		cfg, err := mysql.ParseDSN(adminDSN)
		if err != nil {
			t.Fatal(err)
		}
		cfg.User, cfg.Passwd = "m4probe", password
		cfg.DBName = ""
		return cfg.FormatDSN()
	}
	cfg, err := pgx.ParseConfig(adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	cfg.User, cfg.Password = "m4probe", password
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword("m4probe", password),
		Host:   net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		Path:   "/" + cfg.Database,
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func probeHost(engine string) string {
	if engine == engineMySQL {
		return "%"
	}
	return ""
}

func probeScope(engine, database string) string {
	if engine == enginePostgres {
		return "public.notes"
	}
	return database + ".notes"
}

func probeNotesQuery(engine, database string) string {
	if engine == engineMySQL {
		return "SELECT COUNT(*) FROM " + database + ".notes"
	}
	return "SELECT COUNT(*) FROM notes"
}

func hasUser(users []User, name string) bool {
	for _, u := range users {
		if u.Name == name {
			return true
		}
	}
	return false
}

func hasCatalog(entries []CatalogEntry, name string) bool {
	for _, e := range entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

func TestUserSQLValidation(t *testing.T) {
	if err := validateAccount(engineMySQL, "a", "%"); err != nil {
		t.Fatal(err)
	}
	if err := validateAccount(engineMySQL, "bad'user", "%"); codeOf(err) != CodeUserInvalid {
		t.Fatalf("user err = %v", err)
	}
	if err := validateCatalogName(engineMySQL, "a-b"); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("catalog err = %v", err)
	}
	if _, err := normalizePrivileges(enginePostgres, []string{"GRANT OPTION"}); codeOf(err) != CodeGrantInvalid {
		t.Fatalf("priv err = %v", err)
	}
	if _, err := parseGrantScope(engineMySQL, "a.b.c"); codeOf(err) != CodeGrantInvalid {
		t.Fatalf("scope err = %v", err)
	}
	if strings.Contains(mysqlGrantSQL("GRANT", "u", "%", "db.*", []string{"SELECT"}), "GRANT OPTION") {
		t.Fatal("grant option leaked")
	}
}
