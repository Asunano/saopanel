package database

import (
	"context"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDatabaseExistsErrorMapping(t *testing.T) {
	if code := codeOf(mysqlError(&mysql.MySQLError{Number: 1007})); code != CodeExists {
		t.Fatalf("mysql 1007 code = %s", code)
	}
	if code := codeOf(postgresError(&pgconn.PgError{Code: "42P04"})); code != CodeExists {
		t.Fatalf("postgres 42P04 code = %s", code)
	}
}

func TestDatabaseMissingErrorMapping(t *testing.T) {
	if code := codeOf(mysqlError(&mysql.MySQLError{Number: 1049})); code != CodeDatabaseNotFound {
		t.Fatalf("mysql 1049 code = %s", code)
	}
	if code := codeOf(postgresError(&pgconn.PgError{Code: "3D000"})); code != CodeDatabaseNotFound {
		t.Fatalf("postgres 3D000 code = %s", code)
	}
}

func TestParseRemoteDSNRedactsSecrets(t *testing.T) {
	mysqlSpec, err := parseRemoteDSN(engineMySQL,
		"reader:very-secret@tcp(127.0.0.1:3306)/app?parseTime=false")
	if err != nil {
		t.Fatalf("mysql parse: %v", err)
	}
	if strings.Contains(mysqlSpec.redacted, "very-secret") || !strings.Contains(mysqlSpec.redacted, "***") {
		t.Fatalf("mysql redacted = %q", mysqlSpec.redacted)
	}
	if !strings.Contains(mysqlSpec.secretDSN, "very-secret") {
		t.Fatalf("mysql secret dsn was not retained")
	}

	pgSpec, err := parseRemoteDSN(enginePostgres,
		"postgres://reader:very-secret@127.0.0.1:5432/app?sslmode=disable")
	if err != nil {
		t.Fatalf("postgres parse: %v", err)
	}
	if strings.Contains(pgSpec.redacted, "very-secret") || !strings.Contains(pgSpec.redacted, "REDACTED") {
		t.Fatalf("postgres redacted = %q", pgSpec.redacted)
	}
	if !strings.Contains(pgSpec.secretDSN, "very-secret") {
		t.Fatalf("postgres secret dsn was not retained")
	}
}

func TestParseRemoteDSNRejectsUnsafeInput(t *testing.T) {
	cases := []struct {
		engine string
		dsn    string
	}{
		{engineMySQL, "reader:secret@tcp(127.0.0.1:3306)/app?multiStatements=true"},
		{engineMySQL, "reader:secret@tcp(127.0.0.1:3306)/app?allowAllFiles=true"},
		{enginePostgres, "postgres://reader:secret@127.0.0.1:5432/app?default_transaction_read_only=off"},
		{enginePostgres, "postgres://reader:secret@127.0.0.1:5432/app?options=-c%20default_transaction_read_only%3Doff"},
	}
	for _, tc := range cases {
		if _, err := parseRemoteDSN(tc.engine, tc.dsn); codeOf(err) != CodeDSNInvalid {
			t.Fatalf("%s %q: code = %s", tc.engine, tc.dsn, codeOf(err))
		}
	}
}

func TestMySQLGrantCheck(t *testing.T) {
	allowed := []string{
		"GRANT USAGE ON *.* TO `saopanel_ro`@`%`",
		"GRANT SELECT, SHOW VIEW ON `app`.* TO `saopanel_ro`@`%`",
		"GRANT SELECT ON `insert`.* TO `saopanel_ro`@`%`",
	}
	for _, grant := range allowed {
		if err := checkMySQLGrant(grant); err != nil {
			t.Fatalf("allowed grant rejected: %s: %v", grant, err)
		}
	}
	rejected := []string{
		"GRANT ALL PRIVILEGES ON `app`.* TO `rw`@`%`",
		"GRANT SELECT, INSERT ON `app`.* TO `rw`@`%`",
		"GRANT FILE ON *.* TO `rw`@`%`",
		"GRANT SELECT ON `app`.* TO `rw`@`%` WITH GRANT OPTION",
	}
	for _, grant := range rejected {
		if err := checkMySQLGrant(grant); codeOf(err) != CodePermission {
			t.Fatalf("grant not rejected: %s: %v", grant, err)
		}
	}
}

func TestRemoteMissingSecret(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.module.st.Insert(ctx, Source{
		ID: "remote", Engine: enginePostgres, DisplayName: "Remote",
		DSNRedacted: "postgres://reader:REDACTED@127.0.0.1/app",
		HasSecret:   true, ReadOnly: true,
	}); err != nil {
		t.Fatalf("insert source: %v", err)
	}
	if _, err := h.module.Schema(ctx, "remote"); codeOf(err) != CodeSecretMissing {
		t.Fatalf("schema missing secret: code=%s err=%v", codeOf(err), err)
	}
}
