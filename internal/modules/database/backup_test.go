package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
)

type captureQueue struct {
	specs []jobs.Spec
}

func (q *captureQueue) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	q.specs = append(q.specs, spec)
	return jobs.Job{ID: "job-test", Kind: spec.Kind, Status: jobs.StatusQueued}, true, nil
}

func (q *captureQueue) List(context.Context, int) ([]jobs.Job, error) { return nil, nil }

func (q *captureQueue) Get(context.Context, string) (jobs.Job, error) {
	return jobs.Job{}, jobs.ErrNotFound
}

type testApprover struct {
	nonce string
}

func (a *testApprover) Create(context.Context, approval.Request) (approval.Approval, error) {
	return approval.Approval{ID: "approval-test", Nonce: a.nonce, Status: approval.Approved}, nil
}

func (a *testApprover) Approve(context.Context, string, string) (approval.Approval, error) {
	return approval.Approval{ID: "approval-test", Nonce: a.nonce, Status: approval.Approved}, nil
}

func (a *testApprover) Consume(_ context.Context, nonce, _, _ string) (approval.Approval, error) {
	if nonce != a.nonce {
		return approval.Approval{}, &approval.Error{ErrCode: approval.CodeRequired, Msg: "bad nonce"}
	}
	return approval.Approval{ID: "approval-test", Status: approval.Used}, nil
}

func TestBackupGateAndJobSpecSQLite(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	q := &captureQueue{}
	h.module.deps.Jobs = q
	h.module.deps.Approvals = &testApprover{nonce: "restore-nonce"}
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.EnableManagement(ctx, "app", "", "app"); err != nil {
		t.Fatalf("enable management: %v", err)
	}

	if _, err := h.module.CreateBackup(ctx, "app", "backup"); err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if len(q.specs) != 1 || q.specs[0].Kind != jobs.KindDatabaseDump {
		t.Fatalf("specs = %+v", q.specs)
	}
	run := q.specs[0].Database
	if run == nil || run.Engine != engineSQLite || run.SQLite != h.target ||
		filepath.Ext(run.Archive) != ".db" || run.Keep != databaseBackupKeep {
		t.Fatalf("run = %+v", run)
	}
	if _, err := h.module.CreateBackup(ctx, "app", "bogus"); codeOf(err) != CodeBackupInvalid {
		t.Fatalf("bad kind err = %v", err)
	}
}

func TestRestoreRequiresApprovalAndManagedSource(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	h.module.deps.Jobs = &captureQueue{}
	h.module.deps.Approvals = &testApprover{nonce: "restore-nonce"}
	ctx := approval.WithRole(context.Background(), "admin")
	dir, _ := h.module.backupDir("app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backup-test.db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.module.EnableManagement(ctx, "app", "", "app"); err != nil {
		t.Fatalf("enable management: %v", err)
	}
	if _, err := h.module.RestoreBackup(ctx, "app", "backup-test.db", "bad"); codeOf(err) != CodeApprovalRequired {
		t.Fatalf("bad approval err = %v", err)
	}
	if _, err := h.module.RestoreBackup(ctx, "app", "backup-test.db", "restore-nonce"); err != nil {
		t.Fatalf("restore: %v", err)
	}
}
