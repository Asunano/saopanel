package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/approval"
)

func TestDeleteBackupRequiresTypedName(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.EnableManagement(ctx, "app", "", "app"); err != nil {
		t.Fatalf("enable management: %v", err)
	}
	dir, _ := h.module.backupDir("app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "backup-delete.db"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.module.DeleteBackup(ctx, "app", name, "wrong"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("wrong confirm err = %v", err)
	}
	if err := h.module.DeleteBackup(ctx, "app", name, name); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatalf("backup remains: %v", err)
	}
}

func TestCloneMySQLIntegration(t *testing.T) {
	testCloneIntegration(t, engineMySQL,
		os.Getenv("SAOPANEL_TEST_MYSQL_RO_DSN"), os.Getenv("SAOPANEL_TEST_MYSQL_RW_DSN"))
}

func TestClonePostgresIntegration(t *testing.T) {
	testCloneIntegration(t, enginePostgres,
		os.Getenv("SAOPANEL_TEST_POSTGRES_RO_DSN"), os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN"))
}

func testCloneIntegration(t *testing.T, engine, roDSN, adminDSN string) {
	t.Helper()
	if roDSN == "" || adminDSN == "" {
		t.Skip(engine + " DSNs not set")
	}
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	src, err := h.module.RegisterSource(context.Background(), RegisterInput{
		ID: engine + "-clone", Engine: engine, DSN: roDSN,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := h.module.EnableManagement(ctx, src.ID, adminDSN, src.ID); err != nil {
		t.Fatalf("enable management: %v", err)
	}
	q := &captureQueue{}
	h.module.deps.Jobs = q
	h.module.deps.Approvals = &testApprover{nonce: "clone-nonce"}
	target := "m4_clone_db"
	dropTestDatabase(t, h, src, target)
	t.Cleanup(func() { dropTestDatabase(t, h, src, target) })

	dir, _ := h.module.backupDir(src.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "backup-clone.sql"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("SELECT 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nonce, err := h.module.CloneBackupApproval(ctx, src.ID, name, target, target)
	if err != nil {
		t.Fatalf("clone approval: %v", err)
	}
	job, err := h.module.CloneBackup(ctx, src.ID, name, target, nonce)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if job.ID == "" || len(q.specs) != 1 {
		t.Fatalf("job=%+v specs=%+v", job, q.specs)
	}
	run := q.specs[0].Database
	if run == nil || run.Operation != "clone" || run.Database != target || run.DropOnFailure != target {
		t.Fatalf("run = %+v", run)
	}
	cat, err := h.module.ListCatalog(ctx, src.ID)
	if err != nil || !hasCatalog(cat.Databases, target) {
		t.Fatalf("clone target missing: %+v err=%v", cat.Databases, err)
	}
	if _, err := h.module.CloneBackupApproval(ctx, src.ID, name, target, target); codeOf(err) != CodeExists {
		t.Fatalf("existing target err = %v", err)
	}
}

func dropTestDatabase(t *testing.T, h *harness, src Source, target string) {
	t.Helper()
	s, err := h.module.openAdminSession(context.Background(), src)
	if err != nil {
		return
	}
	defer s.Close()
	stmt := mysqlDropSQL(target)
	if src.Engine == enginePostgres {
		stmt = pgDropSQL(target)
	}
	_, _ = s.conn.ExecContext(context.Background(), stmt)
}
