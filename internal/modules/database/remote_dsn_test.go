package database

import (
	"errors"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

// TestMySQLDSNAcceptsTheURLPeoplePaste: the panel refused `mysql://...` with
// "dsn is invalid" even though every other database tool accepts it. Both forms
// now work, and an unsafe option is still refused.
func TestMySQLDSNAcceptsTheURLPeoplePaste(t *testing.T) {
	cases := []struct{ name, in, wantDB, wantUser, wantAddr string }{
		{"url", "mysql://app:se%40cret@db.internal:3307/shop", "shop", "app", "db.internal:3307"},
		{"url without port", "mysql://app:pw@db.internal/shop", "shop", "app", "db.internal:3306"},
		{"driver form", "app:pw@tcp(db.internal:3306)/shop", "shop", "app", "db.internal:3306"},
		{"mariadb scheme", "mariadb://app:pw@db.internal/shop", "shop", "app", "db.internal:3306"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec, err := parseRemoteDSN(engineMySQL, c.in)
			if err != nil {
				t.Fatalf("refused %q: %v", c.in, err)
			}
			cfg, err := mysql.ParseDSN(spec.secretDSN)
			if err != nil {
				t.Fatalf("the stored dsn does not parse: %v (%s)", err, spec.secretDSN)
			}
			if cfg.DBName != c.wantDB || cfg.User != c.wantUser || cfg.Addr != c.wantAddr {
				t.Fatalf("got db=%q user=%q addr=%q", cfg.DBName, cfg.User, cfg.Addr)
			}
			if strings.Contains(spec.redacted, "p") && !strings.Contains(spec.redacted, "***") {
				t.Fatalf("the redacted dsn kept the password: %s", spec.redacted)
			}
		})
	}
	if _, err := parseRemoteDSN(engineMySQL, "mysql://app:pw@host/db?allowAllFiles=true"); err == nil {
		t.Fatal("an unsafe option smuggled through the URL form was accepted")
	}
	for _, bad := range []string{"", "not a dsn", "mysql://", "/"} {
		if _, err := parseRemoteDSN(engineMySQL, bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

// TestUnknownVariableIsRecognised: MariaDB answers MySQL's read-only variable
// with error 1193, and a registration that treated that as a failure refused the
// database this panel installs itself.
func TestUnknownVariableIsRecognised(t *testing.T) {
	if !isUnknownVariable(&mysql.MySQLError{Number: 1193, Message: "Unknown system variable 'transaction_read_only'"}) {
		t.Fatal("1193 was not recognised as an unknown variable")
	}
	for _, other := range []*mysql.MySQLError{{Number: 1045}, {Number: 1142}} {
		if isUnknownVariable(other) {
			t.Fatalf("%d was swallowed as an unknown variable", other.Number)
		}
	}
	if isUnknownVariable(errors.New("plain")) {
		t.Fatal("a non-driver error was swallowed")
	}
}
