package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

func TestImportRejectsSQLite(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	h.module.deps.Approvals = &testApprover{nonce: "import-nonce"}
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.EnableManagement(ctx, "app", "", "app"); err != nil {
		t.Fatalf("enable management: %v", err)
	}
	if _, err := h.module.ImportApproval(ctx, "app", "dump.sql", "app"); codeOf(err) != CodeManagementUnsupported {
		t.Fatalf("sqlite approval err = %v", err)
	}
	if _, err := h.module.StartImport(ctx, "app", "dump.sql", "import-nonce",
		strings.NewReader("SELECT 1;"), 9); codeOf(err) != CodeManagementUnsupported {
		t.Fatalf("sqlite import err = %v", err)
	}
}

func TestStartImportStagesFileAndQueuesJob(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	src, err := h.module.st.Insert(context.Background(), Source{
		ID: "mdb", Engine: engineMySQL, DisplayName: "MySQL",
		DSNRedacted: "app:***@tcp(127.0.0.1:3306)/appdb", HasSecret: true,
	})
	if err != nil {
		t.Fatalf("insert source: %v", err)
	}
	if src.Database != "appdb" {
		t.Fatalf("source database = %q", src.Database)
	}
	if _, err := h.module.st.SetManagement(ctx, "mdb", true, true); err != nil {
		t.Fatalf("set management: %v", err)
	}
	secret, err := h.module.adminSecretPath("mdb")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("app:secret@tcp(127.0.0.1:3306)/appdb"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := &captureQueue{}
	h.module.deps.Jobs = q
	h.module.deps.Approvals = &testApprover{nonce: "import-nonce"}
	body := "CREATE TABLE t (id INT);\n"
	job, err := h.module.StartImport(ctx, "mdb", "dump.sql", "import-nonce",
		strings.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("start import: %v", err)
	}
	if job.ID == "" || len(q.specs) != 1 {
		t.Fatalf("job=%+v specs=%+v", job, q.specs)
	}
	run := q.specs[0].Database
	if run == nil || run.Operation != "import" || run.Keep != 0 ||
		run.Engine != engineMySQL || run.Database != "appdb" {
		t.Fatalf("run = %+v", run)
	}
	staged, err := os.ReadFile(run.Archive)
	if err != nil || string(staged) != body {
		t.Fatalf("staged = %q err=%v", staged, err)
	}
	info, err := os.Stat(run.Secret)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("job secret mode = %v err=%v", info, err)
	}
}

func TestImportApprovalIsBoundToFileAndTarget(t *testing.T) {
	h := newHarness(t)
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.st.Insert(context.Background(), Source{
		ID: "mdb", Engine: engineMySQL, DisplayName: "MySQL",
		DSNRedacted: "app:***@tcp(127.0.0.1:3306)/appdb", HasSecret: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.module.st.SetManagement(ctx, "mdb", true, true); err != nil {
		t.Fatal(err)
	}
	secret, _ := h.module.adminSecretPath("mdb")
	_ = os.MkdirAll(filepath.Dir(secret), 0o700)
	if err := os.WriteFile(secret, []byte("app:secret@tcp(127.0.0.1:3306)/appdb"), 0o600); err != nil {
		t.Fatal(err)
	}
	approver := &strictApprover{nonce: "strict-nonce"}
	h.module.deps.Approvals = approver
	h.module.deps.Jobs = &captureQueue{}
	nonce, err := h.module.ImportApproval(ctx, "mdb", "dump.sql", "appdb")
	if err != nil {
		t.Fatalf("approval: %v", err)
	}
	if nonce != "strict-nonce" {
		t.Fatalf("nonce = %q", nonce)
	}
	if _, err := h.module.StartImport(ctx, "mdb", "other.sql", nonce,
		strings.NewReader("SELECT 1;"), 9); codeOf(err) != CodeApprovalRequired {
		t.Fatalf("different file err = %v", err)
	}
	if _, err := h.module.ImportApproval(ctx, "mdb", "dump.sql", "wrongdb"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("wrong confirm err = %v", err)
	}
	if _, err := h.module.ImportApproval(ctx, "mdb", "dump.txt", "appdb"); codeOf(err) != CodeImportInvalid {
		t.Fatalf("wrong extension err = %v", err)
	}
}

type strictApprover struct {
	nonce string
	tool  string
	hash  string
}

func (a *strictApprover) Create(_ context.Context, req approval.Request) (approval.Approval, error) {
	a.tool, a.hash = req.Tool, req.ArgsHash
	return approval.Approval{ID: "approval-test", Nonce: a.nonce, Status: approval.Approved}, nil
}

func (a *strictApprover) Approve(context.Context, string, string) (approval.Approval, error) {
	return approval.Approval{ID: "approval-test", Nonce: a.nonce, Status: approval.Approved}, nil
}

func (a *strictApprover) Consume(_ context.Context, nonce, tool, hash string) (approval.Approval, error) {
	if nonce != a.nonce || tool != a.tool || hash != a.hash {
		return approval.Approval{}, &approval.Error{ErrCode: approval.CodeRequired, Msg: "approval mismatch"}
	}
	return approval.Approval{ID: "approval-test", Status: approval.Used}, nil
}
