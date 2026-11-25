package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"saopanel/pkg/protocol"
)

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
		}, cfg.Passwd, ".sql")
	}
	if dsn := os.Getenv("SAOPANEL_TEST_POSTGRES_RW_DSN"); dsn != "" {
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("postgres dsn: %v", err)
		}
		testToolBackup(t, "postgres", protocol.DatabaseRun{
			Engine: "postgres", Database: cfg.Database, Host: cfg.Host,
			Port: itoa(int(cfg.Port)), User: cfg.User,
		}, cfg.Password, ".sql")
	}
}

func testToolBackup(t *testing.T, name string, base protocol.DatabaseRun, password, ext string) {
	t.Helper()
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
	base.Operation = "restore"
	if err := os.WriteFile(secret, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := databaseImport(context.Background(), Spec{Database: &base},
		noopReport, os.Stderr); err != nil {
		t.Fatalf("%s restore: %v", name, err)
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
