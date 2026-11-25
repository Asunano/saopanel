package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

func TestSQLiteDatabaseDumpAndRestore(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "app.db")
	if err := os.WriteFile(source, []byte("sqlite-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "backup-test.db")
	run := &protocol.DatabaseRun{
		SourceID: "app", Engine: "sqlite", Operation: "backup",
		SQLite: source, Archive: archive, Prefix: "backup-", Keep: 2,
	}
	if err := databaseDump(context.Background(), Spec{Database: run}, noopReport, os.Stderr); err != nil {
		t.Fatalf("dump: %v", err)
	}
	if got, err := os.ReadFile(archive); err != nil || string(got) != "sqlite-bytes" {
		t.Fatalf("archive = %q err=%v", got, err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := databaseImport(context.Background(), Spec{Database: &protocol.DatabaseRun{
		SourceID: "app", Engine: "sqlite", Operation: "restore",
		SQLite: source, Archive: archive,
	}}, noopReport, os.Stderr); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, err := os.ReadFile(source); err != nil || string(got) != "sqlite-bytes" {
		t.Fatalf("restored = %q err=%v", got, err)
	}
}

func TestDatabaseBackupRetention(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"backup-1.db", "backup-2.db", "backup-3.db"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pruneDatabaseBackups(dir, "backup-", 2)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("retained %d files, want 2", len(entries))
	}
}
