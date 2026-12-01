package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

func TestPublishDatabaseDumpNoOverwriteRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "dump.tmp")
	dst := filepath.Join(dir, "dump.sql")
	if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := publishDatabaseDump(tmp, &protocol.DatabaseRun{Archive: dst, NoOverwrite: true})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v", err)
	}
	if body, _ := os.ReadFile(dst); string(body) != "old" {
		t.Fatalf("target changed: %q", body)
	}
}

func TestPublishDatabaseDumpNoOverwriteCreatesTarget(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "dump.tmp")
	dst := filepath.Join(dir, "dump.sql")
	if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishDatabaseDump(tmp, &protocol.DatabaseRun{Archive: dst, NoOverwrite: true}); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(dst); string(body) != "new" {
		t.Fatalf("target = %q", body)
	}
	if _, err := os.Lstat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file still present: %v", err)
	}
}
