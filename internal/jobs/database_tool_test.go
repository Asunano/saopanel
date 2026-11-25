package jobs

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"

	"saopanel/pkg/protocol"
)

const probeTable = "saopanel_backup_probe"

func TestDatabaseToolIntegration(t *testing.T) {
	if dsn := os.Getenv("SAOPANEL_TEST_MYSQL_RW_DSN"); dsn != "" {
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("mysql dsn: %v", err)
		}
		host, port, err := splitHostPort(cfg.Addr)
		if err != nil {
			t.Fatal(err)
		}
		testToolBackup(t, "mysql", protocol.DatabaseRun{
			Engine: "mysql", Database: cfg.DBName, Host: host, Port: port, User: cfg.User,
		}, cfg.Passwd, ".sql", dsn)
	}
	if dsn := os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN"); dsn != "" {
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("postgres dsn: %v", err)
		}
		testToolBackup(t, "postgres", protocol.DatabaseRun{
			Engine: "postgres", Database: cfg.Database, Host: cfg.Host,
			Port: itoa(int(cfg.Port)), User: cfg.User,
		}, cfg.Password, ".sql", dsn)
	}
}

func testToolBackup(t *testing.T, name string, base protocol.DatabaseRun, password, ext, dsn string) {
	t.Helper()
	db := openProbeDB(t, name, dsn)
	dir := t.TempDir()
	secret := filepath.Join(dir, "password")
	if err := os.WriteFile(secret, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "dump"+ext)
	staging := filepath.Join(dir, "safety"+ext)
	base.SourceID = name + "-test"
	base.Operation = "backup"
	base.Archive = archive
	base.Staging = staging
	base.Secret = secret
	base.Prefix = "dump-"
	base.Keep = 7
	if err := databaseDump(context.Background(), Spec{Database: &base},
		noopReport, os.Stderr); err != nil {
		t.Fatalf("%s dump: %v", name, err)
	}
	if info, err := os.Stat(archive); err != nil || info.Size() == 0 {
		t.Fatalf("%s archive: %v", name, err)
	}
	if _, err := db.Exec("DELETE FROM " + probeTable); err != nil {
		t.Fatalf("%s clear probe: %v", name, err)
	}
	base.Operation = "restore"
	if err := os.WriteFile(secret, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := databaseImport(context.Background(), Spec{Database: &base},
		noopReport, os.Stderr); err != nil {
		t.Fatalf("%s restore: %v", name, err)
	}
	assertProbeRow(t, name, db)
	testToolImport(t, name, &base, db, password, secret, dir, ext)
}

func testToolImport(t *testing.T, name string, base *protocol.DatabaseRun, db *sql.DB, password, secret, dir, ext string) {
	t.Helper()
	importArchive := filepath.Join(dir, "import"+ext)
	base.Operation = "import"
	base.Archive = importArchive
	base.Staging = filepath.Join(dir, "import-safety"+ext)
	if err := os.WriteFile(secret, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := databaseDump(context.Background(), Spec{Database: base},
		noopReport, os.Stderr); err != nil {
		t.Fatalf("%s import dump: %v", name, err)
	}
	if _, err := db.Exec("DELETE FROM " + probeTable); err != nil {
		t.Fatalf("%s clear before import: %v", name, err)
	}
	if err := os.WriteFile(secret, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := databaseImport(context.Background(), Spec{Database: base},
		noopReport, os.Stderr); err != nil {
		t.Fatalf("%s import: %v", name, err)
	}
	assertProbeRow(t, name, db)
	if _, err := os.Stat(importArchive); !os.IsNotExist(err) {
		t.Fatalf("%s import archive still exists: %v", name, err)
	}
}

func openProbeDB(t *testing.T, name, dsn string) *sql.DB {
	t.Helper()
	driver := name
	if name == "postgres" {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatalf("%s open: %v", name, err)
	}
	if _, err := db.Exec("DROP TABLE IF EXISTS " + probeTable); err != nil {
		t.Fatalf("%s drop probe: %v", name, err)
	}
	if _, err := db.Exec("CREATE TABLE " + probeTable + " (id INT PRIMARY KEY, note VARCHAR(64))"); err != nil {
		t.Fatalf("%s create probe: %v", name, err)
	}
	if _, err := db.Exec("INSERT INTO " + probeTable + " (id, note) VALUES (1, 'kept')"); err != nil {
		t.Fatalf("%s insert probe: %v", name, err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec("DROP TABLE IF EXISTS " + probeTable)
		_ = db.Close()
	})
	return db
}

func assertProbeRow(t *testing.T, name string, db *sql.DB) {
	t.Helper()
	var note string
	if err := db.QueryRow("SELECT note FROM saopanel_backup_probe WHERE id = 1").Scan(&note); err != nil {
		t.Fatalf("%s probe row: %v", name, err)
	}
	if note != "kept" {
		t.Fatalf("%s probe note = %q", name, note)
	}
}

func splitHostPort(addr string) (string, string, error) {
	if i := lastColon(addr); i >= 0 {
		return addr[:i], addr[i+1:], nil
	}
	return "", "", os.ErrInvalid
}

func lastColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			return i
		}
	}
	return -1
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
