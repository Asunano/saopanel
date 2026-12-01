package jobs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestDatabaseImportKeepsSafetyWhenRollbackFails(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "backup.sql")
	staging := archive + ".safety"
	if err := os.WriteFile(archive, []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	ops := databaseRestoreOps{
		dump: func(_ context.Context, _ *protocol.DatabaseRun, _ string, output string, _ io.Writer) error {
			return os.WriteFile(output, []byte("safety"), 0o600)
		},
		importFile: func(context.Context, *protocol.DatabaseRun, string, string, io.Writer) error {
			return errors.New("import failed")
		},
	}
	err := databaseImportRun(context.Background(), restoreRunForTest(archive, staging),
		noopReport, io.Discard, ops)
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("rollback failure = %v", err)
	}
	if _, err := os.Stat(staging); err != nil {
		t.Fatalf("safety dump removed after failed rollback: %v", err)
	}
}

func TestDatabaseImportRemovesSafetyAfterRollbackSucceeds(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "backup.sql")
	staging := archive + ".safety"
	if err := os.WriteFile(archive, []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	ops := databaseRestoreOps{
		dump: func(_ context.Context, _ *protocol.DatabaseRun, _ string, output string, _ io.Writer) error {
			return os.WriteFile(output, []byte("safety"), 0o600)
		},
		importFile: func(_ context.Context, _ *protocol.DatabaseRun, _ string, input string, _ io.Writer) error {
			calls++
			if input == archive {
				return errors.New("import failed")
			}
			return nil
		},
	}
	err := databaseImportRun(context.Background(), restoreRunForTest(archive, staging),
		noopReport, io.Discard, ops)
	if err == nil || !strings.Contains(err.Error(), "original data restored") || calls != 2 {
		t.Fatalf("rollback success = %v, calls=%d", err, calls)
	}
	if _, err := os.Stat(staging); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("safety dump remains after successful rollback: %v", err)
	}
}

func restoreRunForTest(archive, staging string) *protocol.DatabaseRun {
	return &protocol.DatabaseRun{
		Engine: "mysql", Socket: "/run/saopanel/mariadb/mysqld.sock",
		Operation: "restore", Archive: archive, Staging: staging,
	}
}
