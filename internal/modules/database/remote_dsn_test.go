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

// TestDSNShapesPeopleActuallyType: the same refusal twice over a different
// character. net/url rejects a password containing # or %, and a bare word with
// an '@' is not a URL at all — none of those should come back as "dsn is
// invalid" without the panel saying which shape it wanted.
func TestDSNShapesPeopleActuallyType(t *testing.T) {
	ok := []string{
		"mysql://ro:p@ss@db.internal:3306/shop",
		"mysql://ro:p#ss@db.internal:3306/shop",
		"mysql://ro:p%ss@db.internal:3306/shop",
		"MySQL://ro:x@db.internal/shop",
		"mysql://ro:x@db.internal:3306/shop?charset=utf8mb4",
		"ro:x@tcp(db.internal)/shop",
	}
	for _, in := range ok {
		if _, err := parseRemoteDSN(engineMySQL, in); err != nil {
			t.Fatalf("%q was refused: %v", in, err)
		}
	}

	// The engine selector wins the argument before the parser does.
	_, err := parseRemoteDSN(engineMySQL, "postgres://ro:x@db.internal:5432/shop")
	if err == nil || !strings.Contains(err.Error(), "pick postgres") {
		t.Fatalf("a postgres dsn under the mysql engine = %v", err)
	}

	// A rejected dsn never echoes what might be a password.
	secret := "Sup3rSecret"
	for _, in := range []string{
		"not-a-dsn",
		secret + "@hostish",
		"mysql://ro:" + secret + "@" + secret,
	} {
		_, err := parseRemoteDSN(engineMySQL, in)
		if err == nil {
			t.Fatalf("%q was accepted", in)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("the refusal leaked the secret: %v", err)
		}
	}
}
