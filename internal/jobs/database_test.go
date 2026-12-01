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

func TestDatabaseSocketCommandsCarrySocketAndPackagedBinaries(t *testing.T) {
	my := &protocol.DatabaseRun{
		Engine: "mysql", Socket: "/run/saopanel/mariadb/mysqld.sock",
		User: "saopanel", Database: "appdb",
		DumpBin:   "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb-dump",
		ImportBin: "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb",
	}
	assertMySQLSocketCommand(t, my)

	pg := &protocol.DatabaseRun{
		Engine: "postgres", Socket: "/run/saopanel/postgresql",
		User: "saopanel", Database: "appdb",
		DumpBin:   "/opt/saopanel/apps/postgresql/current/sbin/pg_dump",
		ImportBin: "/opt/saopanel/apps/postgresql/current/sbin/psql",
	}
	assertPostgresSocketCommand(t, pg)
}

func assertMySQLSocketCommand(t *testing.T, my *protocol.DatabaseRun) {
	t.Helper()
	tool, args := dumpCommand(my)
	if tool != my.DumpBin {
		t.Fatalf("mysql socket dump tool = %q", tool)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--socket=/run/saopanel/mariadb/mysqld.sock",
		"--protocol=socket",
		"--databases appdb",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("mysql socket dump args %q missing %q", joined, want)
		}
	}
	if strings.Contains(joined, "--host=") || strings.Contains(joined, "--port=") {
		t.Fatalf("mysql socket dump args retained tcp flags: %q", joined)
	}
	tool, args = importCommand(my)
	if tool != my.ImportBin {
		t.Fatalf("mysql socket import tool = %q", tool)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--socket=") ||
		!strings.Contains(joined, "--protocol=socket") ||
		strings.Contains(joined, "--host=") || strings.Contains(joined, "--port=") {
		t.Fatalf("mysql socket import args = %q", joined)
	}
	if hasEnv(databaseEnv(my, "must-not-be-used"), "MYSQL_PWD") {
		t.Fatal("socket mode set MYSQL_PWD")
	}
	if secret, err := readJobSecret(my); err != nil || secret != "" {
		t.Fatalf("socket secret = %q, %v", secret, err)
	}
}

func assertPostgresSocketCommand(t *testing.T, pg *protocol.DatabaseRun) {
	t.Helper()
	tool, args := dumpCommand(pg)
	if tool != pg.DumpBin {
		t.Fatalf("postgres socket dump tool = %q", tool)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--host=/run/saopanel/postgresql") ||
		strings.Contains(joined, "--port=") {
		t.Fatalf("postgres socket dump args = %q", joined)
	}
	tool, args = importCommand(pg)
	if tool != pg.ImportBin {
		t.Fatalf("postgres socket import tool = %q", tool)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--host=/run/saopanel/postgresql") ||
		strings.Contains(joined, "--port=") {
		t.Fatalf("postgres socket import args = %q", joined)
	}
	if hasEnv(databaseEnv(pg, "must-not-be-used"), "PGPASSWORD") {
		t.Fatal("socket mode set PGPASSWORD")
	}
}

func TestDatabaseTCPUsesHistoricalPasswordPath(t *testing.T) {
	my := &protocol.DatabaseRun{
		Engine: "mysql", Host: "127.0.0.1", Port: "3306",
		User: "app", Database: "appdb",
	}
	tool, args := dumpCommand(my)
	if tool != "mysqldump" {
		t.Fatalf("tcp dump tool = %q", tool)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--host=127.0.0.1") ||
		!strings.Contains(joined, "--port=3306") ||
		!strings.Contains(joined, "--user=app") {
		t.Fatalf("tcp dump args = %q", joined)
	}
	if !hasEnv(databaseEnv(my, "secret"), "MYSQL_PWD=secret") {
		t.Fatal("tcp mode did not pass MYSQL_PWD")
	}
}

func TestDatabaseSocketSpecAllowsServiceUser(t *testing.T) {
	spec := Spec{
		Kind: KindDatabaseDump, Target: "mariadb", Priority: PriorityManual,
		RunAs: RunAsService,
		Database: &protocol.DatabaseRun{
			SourceID: "mariadb", Engine: "mysql", Operation: "backup",
			Database: "appdb", User: "saopanel",
			Socket:  filepath.Join(t.TempDir(), "mysqld.sock"),
			Archive: filepath.Join(t.TempDir(), "b.sql"),
		},
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("database socket spec rejected: %v", err)
	}
}

func hasEnv(env []string, want string) bool {
	for _, value := range env {
		if value == want {
			return true
		}
	}
	return false
}
