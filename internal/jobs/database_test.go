package jobs

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestDatabaseDumpAndImportCommands(t *testing.T) {
	pg := &protocol.DatabaseRun{Engine: "postgres", Host: "db", Port: "5432", User: "app", Database: "appdb"}
	tool, args := dumpCommand(pg)
	if tool != "pg_dump" {
		t.Fatalf("postgres dump tool = %q", tool)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--clean", "--if-exists", "--format=plain"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("pg_dump args %q missing %q", joined, want)
		}
	}
	tool, args = importCommand(pg)
	if tool != "psql" {
		t.Fatalf("postgres import tool = %q", tool)
	}
	if strings.Contains(strings.Join(args, " "), "-f") {
		t.Fatalf("psql must read stdin, args = %v", args)
	}

	my := &protocol.DatabaseRun{Engine: "mysql", Host: "db", Port: "3306", User: "app", Database: "appdb"}
	tool, args = dumpCommand(my)
	if tool != "mysqldump" || !strings.Contains(strings.Join(args, " "), "--single-transaction") {
		t.Fatalf("mysql dump = %q %v", tool, args)
	}
	tool, _ = importCommand(my)
	if tool != "mysql" {
		t.Fatalf("mysql import tool = %q", tool)
	}
}

func TestSQLiteDatabaseDumpAndRestore(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "app.db")
	db, err := sql.Open("sqlite", sqliteTestURI(source, true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO items (value) VALUES ('kept')`); err != nil {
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
	if _, err := db.Exec(`INSERT INTO items (value) VALUES ('changed')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := databaseImport(context.Background(), Spec{Database: &protocol.DatabaseRun{
		SourceID: "app", Engine: "sqlite", Operation: "restore",
		SQLite: source, Archive: archive,
	}}, noopReport, os.Stderr); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored, err := sql.Open("sqlite", sqliteTestURI(source, false))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	rows, err := restored.Query(`SELECT value FROM items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	if strings.Join(got, ",") != "kept" {
		t.Fatalf("restored rows = %v", got)
	}
}

func sqliteTestURI(path string, wal bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := u.Query()
	if wal {
		q.Add("_pragma", "journal_mode(WAL)")
	}
	u.RawQuery = q.Encode()
	return u.String()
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
