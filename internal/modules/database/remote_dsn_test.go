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
	for _, raw := range []string{
		"mysql://app:pw@host/db?allowAllFiles=true",
		"mysql://app:pw@host/db?allowFallbackToPlaintext=true",
	} {
		if _, err := parseRemoteDSN(engineMySQL, raw); err == nil {
			t.Fatalf("an unsafe option smuggled through the URL form was accepted: %s", raw)
		}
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
		"mysql://p@ss:" + secret + "@host",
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

// TestPasswordPunctuationRoundTrips: the structured form and the parser must
// agree byte for byte for every character a URL would otherwise eat. Both
// engines are checked because MySQL decodes in this package while Postgres
// decodes inside pgx.
func TestPasswordPunctuationRoundTrips(t *testing.T) {
	passwords := []string{
		"p@ss", "p:ss", "p/ss", "p?ss", "p#ss", "p%ss", "p%40ss", "p ss", "p@:/?#% ss",
	}
	for _, engine := range []string{engineMySQL, enginePostgres} {
		for _, pass := range passwords {
			in := ProbeInput{Engine: engine, Host: "db.internal", Port: "3307", User: "ro", Password: pass, Database: "shop"}
			spec, err := parseRemoteDSN(engine, in.DSNString())
			if err != nil {
				t.Fatalf("%s password %q: refused: %v", engine, pass, err)
			}
			info, err := remoteDialInfo(engine, spec.secretDSN)
			if err != nil {
				t.Fatalf("%s password %q: dial info: %v", engine, pass, err)
			}
			if info.Password != pass {
				t.Fatalf("%s password %q: stored %q", engine, pass, info.Password)
			}
			if strings.Contains(spec.redacted, pass) {
				t.Fatalf("%s password %q leaked into redacted dsn %q", engine, pass, spec.redacted)
			}
		}
	}
}

// TestRemoteDSNIPv6Host: the form asks for a bare address; the URL needs
// brackets, and the driver's host must come back without them.
func TestRemoteDSNIPv6Host(t *testing.T) {
	for _, host := range []string{"::1", "[::1]"} {
		for _, engine := range []string{engineMySQL, enginePostgres} {
			in := ProbeInput{Engine: engine, Host: host, Port: "3307", User: "ro", Password: "p", Database: "shop"}
			spec, err := parseRemoteDSN(engine, in.DSNString())
			if err != nil {
				t.Fatalf("%s host %q: %v", engine, host, err)
			}
			info, err := remoteDialInfo(engine, spec.secretDSN)
			if err != nil {
				t.Fatalf("%s host %q: dial info: %v", engine, host, err)
			}
			if info.Host != "::1" || info.Port != "3307" {
				t.Fatalf("%s host %q: got %s:%s", engine, host, info.Host, info.Port)
			}
		}
	}
}

// TestRemoteDSNRejectsUnsafeText: a dsn is one line. A CR/LF from a paste (or
// from a percent-decoded credential) must not reach the 0600 secret file.
func TestRemoteDSNRejectsUnsafeText(t *testing.T) {
	cases := []struct{ engine, raw string }{
		{engineMySQL, "mysql://ro:p\nss@db.internal/shop"},
		{engineMySQL, "mysql://ro:p%0Ass@db.internal/shop"},
		{engineMySQL, "mysql://ro:p\x00ss@db.internal/shop"},
		{enginePostgres, "postgres://ro:p\nss@db.internal/shop"},
		{enginePostgres, "postgres://ro:p%0Ass@db.internal/shop"},
	}
	for _, c := range cases {
		if _, err := parseRemoteDSN(c.engine, c.raw); err == nil {
			t.Fatalf("%s accepted a multi-line dsn", c.engine)
		}
	}
	long := "mysql://ro:p@" + strings.Repeat("h", maxRemoteDSN) + "/shop"
	if _, err := parseRemoteDSN(engineMySQL, long); err == nil {
		t.Fatal("an over-long dsn was accepted")
	}
}

// TestMySQLDSNRejectsNonTCPAndPasswordWithoutUser: unix(...) is a local socket,
// not the host:port feature the form offers; a password without a user is
// dropped by the driver when it reformats.
func TestMySQLDSNRejectsNonTCPAndPasswordWithoutUser(t *testing.T) {
	for _, raw := range []string{
		"ro:p@unix(/tmp/mysql.sock)/shop",
		"mysql://ro@unix(/tmp/mysql.sock)/shop",
		"mysql://:p@db.internal/shop",
		"mysql://a%3Ab:p@db.internal/shop",
	} {
		if _, err := parseRemoteDSN(engineMySQL, raw); err == nil {
			t.Fatalf("%q was accepted", raw)
		}
	}
}

// TestMySQLURLDecodesCredentialsOnce: a structured password is encoded on the
// way in; a hand-typed dsn that is not valid percent-encoding stays literal
// instead of being rejected.
func TestMySQLURLDecodesCredentialsOnce(t *testing.T) {
	spec, err := parseRemoteDSN(engineMySQL, "mysql://ro:p%40ss@db.internal/shop")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mysql.ParseDSN(spec.secretDSN)
	if err != nil || cfg.Passwd != "p@ss" {
		t.Fatalf("decoded password = %q err=%v", cfg.Passwd, err)
	}
	spec, err = parseRemoteDSN(engineMySQL, "mysql://ro:p%ss@db.internal/shop")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = mysql.ParseDSN(spec.secretDSN)
	if cfg.Passwd != "p%ss" {
		t.Fatalf("literal password = %q", cfg.Passwd)
	}
}

// TestPostgresRejectsEncodedReadOnlyOverride: percent-encoding must not hide a
// session setting the panel relies on.
func TestPostgresRejectsEncodedReadOnlyOverride(t *testing.T) {
	raw := "postgres://ro:p@db.internal/shop?%64efault_transaction_read_only=off"
	if _, err := parseRemoteDSN(enginePostgres, raw); err == nil {
		t.Fatal("an encoded read-only override was accepted")
	}
}

// TestPostgresRejectsLocalFileSettings: pgx reads passfile/service/sslkey
// before returning a config. A probe that can name any host must not also name
// a panel-local file, or the credential in that file can be handed to a fake
// server.
func TestPostgresRejectsLocalFileSettings(t *testing.T) {
	for _, raw := range []string{
		"postgres://ro:p@db.internal/shop?passfile=/root/.pgpass",
		"postgres://ro:p@db.internal/shop?%70assfile=%2Froot%2F.pgpass",
		"postgres://ro:p@db.internal/shop?servicefile=/etc/passwd",
		"postgres://ro:p@db.internal/shop?sslkey=/etc/ssl/private/db.key",
		"host=db.internal user=ro password=p dbname=shop passfile=/root/.pgpass",
		"host=db.internal user=ro password=p dbname=shop passfile = /root/.pgpass",
		"postgres://ro:p@/shop?host=/var/run/postgresql",
		"postgres://ro:p@127.0.0.1/shop?host=127.0.0.1,/var/run/postgresql",
	} {
		if _, err := parseRemoteDSN(enginePostgres, raw); err == nil {
			t.Fatalf("%q was accepted", raw)
		}
	}
	// A password that merely contains the word is not a setting.
	if _, err := parseRemoteDSN(enginePostgres, "postgres://ro:passfilep@db.internal/shop"); err != nil {
		t.Fatalf("a password containing 'passfile' was refused: %v", err)
	}
}
