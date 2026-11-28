package database

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
)

// remoteSpec is the validated, one-time registration input. secretDSN is what
// goes into the 0600 file; redacted is the only DSN-shaped value that leaves
// the process.
type remoteSpec struct {
	engine    string
	secretDSN string
	redacted  string
}

type dialInfo struct {
	Host     string
	Port     string
	User     string
	Database string
	Password string
}

// schemeOf names the URL scheme a dsn starts with, if any.
func schemeOf(raw string) string {
	idx := strings.Index(raw, "://")
	if idx <= 0 {
		return ""
	}
	switch s := strings.ToLower(strings.TrimSpace(raw[:idx])); s {
	case "mysql", "mariadb":
		return engineMySQL
	case "postgres", "postgresql":
		return enginePostgres
	default:
		return s
	}
}

func parseRemoteDSN(engine, raw string) (remoteSpec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is required for this engine")
	}
	if other := schemeOf(raw); other != "" && other != engine && !(engine == engineMySQL && other == "mariadb") {
		return remoteSpec{}, coded(CodeEngine, fmt.Sprintf(
			"this is a %s dsn but the engine selector says %s; pick %s", other, engine, other))
	}
	switch engine {
	case engineMySQL:
		return parseMySQLDSN(raw)
	case enginePostgres:
		return parsePostgresDSN(raw)
	default:
		return remoteSpec{}, coded(CodeEngine, "database engine is not supported")
	}
}

// normalizeMySQLDSN turns the shapes people actually paste into the driver's
// form. `mysql://user:pass@host:port/db` is what every other database tool takes,
// and answering "dsn is invalid" to a correct URL was the panel's failure, not
// the operator's. The Go driver's own form (user:pass@tcp(host:port)/db) passes
// through untouched.
//
// The split is done by hand rather than with net/url: a password containing #,
// %, ? or an unescaped / is a URL syntax error, and refusing it would be exactly
// the same mistake in a smaller place. Everything before the last '@' is
// credentials, everything after it is location.
func normalizeMySQLDSN(raw string) string {
	trimmed, isURL := stripMySQLScheme(raw)
	if !isURL {
		return strings.TrimSpace(raw)
	}
	cfg, ok := mysqlURIConfig(trimmed)
	if !ok {
		return strings.TrimSpace(raw)
	}
	return cfg.FormatDSN()
}

// stripMySQLScheme reports whether raw is written as a URL and returns it
// without the scheme.
func stripMySQLScheme(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	for _, scheme := range []string{"mysql://", "mariadb://"} {
		if strings.HasPrefix(lower, scheme) {
			return raw[len(scheme):], true
		}
	}
	return raw, false
}

// mysqlURIConfig splits user:pass@host:port/db?params without a URL parser.
func mysqlURIConfig(rest string) (*mysql.Config, bool) {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"

	location := rest
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo, after := rest[:at], rest[at+1:]
		user, pass, _ := strings.Cut(userinfo, ":")
		cfg.User = user
		cfg.Passwd = pass
		location = after
	}

	if idx := strings.Index(location, "/"); idx >= 0 {
		cfg.DBName = location[idx+1:]
		location = location[:idx]
	}
	if idx := strings.Index(cfg.DBName, "?"); idx >= 0 {
		cfg.Params = map[string]string{}
		for _, pair := range strings.Split(cfg.DBName[idx+1:], "&") {
			k, v, _ := strings.Cut(pair, "=")
			if k != "" {
				cfg.Params[k] = v
			}
		}
		cfg.DBName = cfg.DBName[:idx]
	}
	location = strings.TrimSpace(location)
	if location == "" {
		return nil, false
	}
	cfg.Addr = location
	if _, _, err := net.SplitHostPort(cfg.Addr); err != nil {
		cfg.Addr = net.JoinHostPort(cfg.Addr, "3306")
	}
	return cfg, true
}

// redactDSN keeps the shape of what was typed and hides the secret.
//
// A rejected dsn has to be recognisable to the person who typed it — they need to
// see which part the panel choked on — but the string is the one thing in this
// flow that may be a password. So: the scheme survives, the user name survives
// when it is separated by a colon, and everything else is masked. A bare word
// with an '@' in it (somebody pasted a password) prints as «…@***», never as the
// value itself.
func redactDSN(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "(empty)"
	}
	scheme := ""
	if idx := strings.Index(raw, "://"); idx > 0 {
		scheme = raw[:idx] + "://"
		raw = raw[idx+3:]
	}
	at := strings.LastIndex(raw, "@")
	if at < 0 {
		return fmt.Sprintf("%s«%d chars»", scheme, len(raw))
	}
	userinfo, location := raw[:at], raw[at+1:]
	masked := "***"
	if colon := strings.Index(userinfo, ":"); colon > 0 {
		masked = userinfo[:colon] + ":***"
	}
	return fmt.Sprintf("%s%s@%s", scheme, masked, maskLocation(location))
}

// maskLocation keeps host:port/db only when it looks like one.
func maskLocation(location string) string {
	for _, r := range location {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == ':', r == '/', r == '_', r == '[', r == ']', r == '?', r == '=', r == '&':
		default:
			return "***"
		}
	}
	host := location
	if idx := strings.Index(host, "/"); idx >= 0 {
		host = host[:idx]
	}
	// A bare word is not a host: without a dot, a port or IPv6 brackets it is far
	// more likely to be the password somebody pasted than a server name.
	if !strings.ContainsAny(host, ".:[") {
		return "***"
	}
	return location
}

func parseMySQLDSN(raw string) (remoteSpec, error) {
	cfg, err := mysql.ParseDSN(normalizeMySQLDSN(raw))
	if err != nil {
		return remoteSpec{}, coded(CodeDSNInvalid, fmt.Sprintf(
			"dsn is invalid: got %s; use mysql://user:pass@host:3306/dbname or user:pass@tcp(host:3306)/dbname",
			redactDSN(raw)))
	}
	if cfg.DBName == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, fmt.Sprintf(
			"dsn must name a database: got %s; use mysql://user:pass@host:3306/dbname", redactDSN(raw)))
	}
	if cfg.MultiStatements || cfg.AllowAllFiles || cfg.AllowOldPasswords || cfg.AllowCleartextPasswords {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn contains unsafe options")
	}
	cfg.ParseTime = true
	cfg.Timeout = remoteConnectTimeout
	cfg.ReadTimeout = remoteConnectTimeout
	cfg.WriteTimeout = remoteConnectTimeout
	cfg.MultiStatements = false
	secret := cfg.FormatDSN()
	redactedCfg := *cfg
	redactedCfg.Passwd = "***"
	return remoteSpec{engine: engineMySQL, secretDSN: secret, redacted: redactedCfg.FormatDSN()}, nil
}

func parsePostgresDSN(raw string) (remoteSpec, error) {
	cfg, err := pgx.ParseConfig(raw)
	if err != nil {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is invalid")
	}
	if strings.TrimSpace(cfg.Database) == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must name a database")
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "default_transaction_read_only") ||
		strings.Contains(lower, "options=") && strings.Contains(lower, "read_only") {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must not override read-only session settings")
	}
	return remoteSpec{engine: enginePostgres, secretDSN: raw, redacted: redactedPostgresDSN(cfg)}, nil
}

func redactedPostgresDSN(cfg *pgx.ConnConfig) string {
	host := cfg.Host
	if host == "" {
		host = "localhost"
	}
	port := cfg.Port
	if port == 0 {
		port = 5432
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.User, "REDACTED"),
		Host:   net.JoinHostPort(host, strconv.Itoa(int(port))),
		Path:   "/" + cfg.Database,
	}
	return u.String()
}

func remoteDialInfo(engine, raw string) (dialInfo, error) {
	switch engine {
	case engineMySQL:
		cfg, err := mysql.ParseDSN(normalizeMySQLDSN(raw))
		if err != nil || cfg.DBName == "" {
			return dialInfo{}, coded(CodeDSNInvalid,
				"dsn is invalid: use mysql://user:pass@host:3306/dbname")
		}
		host, port, err := net.SplitHostPort(cfg.Addr)
		if err != nil {
			return dialInfo{}, coded(CodeDSNInvalid, "mysql dsn must use tcp(host:port)")
		}
		return dialInfo{Host: host, Port: port, User: cfg.User, Database: cfg.DBName, Password: cfg.Passwd}, nil
	case enginePostgres:
		cfg, err := pgx.ParseConfig(strings.TrimSpace(raw))
		if err != nil || cfg.Database == "" {
			return dialInfo{}, coded(CodeDSNInvalid, "dsn is invalid")
		}
		return dialInfo{Host: cfg.Host, Port: strconv.Itoa(int(cfg.Port)), User: cfg.User, Database: cfg.Database, Password: cfg.Password}, nil
	default:
		return dialInfo{}, coded(CodeEngine, "database engine is not supported")
	}
}
