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

// remoteSpec is validated registration input: secretDSN goes into the 0600
// file, redacted is the only DSN-shaped value that leaves the process.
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

// maxRemoteDSN bounds what a pasted dsn can make the panel scan and store.
const maxRemoteDSN = 8 << 10

func parseRemoteDSN(engine, raw string) (remoteSpec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is required for this engine")
	}
	if err := checkDSNText(raw); err != nil {
		return remoteSpec{}, err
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

// checkDSNText keeps the value one line: a CR/LF or NUL in a credential is never
// intentional and makes the secret file look like more than one record.
func checkDSNText(raw string) error {
	if len(raw) > maxRemoteDSN {
		return coded(CodeDSNInvalid, fmt.Sprintf("dsn is too long (max %d bytes)", maxRemoteDSN))
	}
	if strings.ContainsAny(raw, "\r\n\x00") {
		return coded(CodeDSNInvalid, "dsn must be a single line without control characters")
	}
	return nil
}

// normalizeMySQLDSN turns `mysql://user:pass@host:port/db` into the driver's
// form (user:pass@tcp(host:port)/db) and leaves the driver's form untouched.
// The split is by hand because an unescaped / in a password is a URL syntax
// error; user, password and database are percent-decoded.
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

// decodeURLPart decodes a well-formed escape; a bare '%' (already accepted by
// this form) stays literal rather than invalidating the whole dsn.
func decodeURLPart(value string) string {
	if decoded, err := url.PathUnescape(value); err == nil {
		return decoded
	}
	return value
}

// checkMySQLURLCredentials rejects shapes the driver would resolve differently:
// a password without a user, and a user name containing ':'.
func checkMySQLURLCredentials(raw string) error {
	rest, isURL := stripMySQLScheme(raw)
	if !isURL {
		return nil
	}
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return nil
	}
	user, pass, _ := strings.Cut(rest[:at], ":")
	if user == "" && pass != "" {
		return coded(CodeDSNInvalid, "dsn has a password but no user name")
	}
	if strings.Contains(decodeURLPart(user), ":") {
		return coded(CodeDSNInvalid, "user name must not contain ':'")
	}
	return nil
}

// mysqlURIConfig splits user:pass@host:port/db?params without a URL parser.
func mysqlURIConfig(rest string) (*mysql.Config, bool) {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"

	location := rest
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo, after := rest[:at], rest[at+1:]
		user, pass, _ := strings.Cut(userinfo, ":")
		cfg.User = decodeURLPart(user)
		cfg.Passwd = decodeURLPart(pass)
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
	cfg.DBName = decodeURLPart(cfg.DBName)
	location = strings.TrimSpace(location)
	if location == "" {
		return nil, false
	}
	cfg.Addr = location
	if host, port, err := net.SplitHostPort(location); err == nil {
		if port == "" {
			cfg.Addr = joinHostPort(host, "3306")
		} else if !validPort(port) {
			return nil, false
		}
	} else {
		cfg.Addr = joinHostPort(location, "3306")
	}
	return cfg, true
}

// joinHostPort brackets IPv6 exactly once: pasted `[::1]` must not become `[[::1]]`.
func joinHostPort(host, port string) string {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return net.JoinHostPort(host, port)
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n < 65536
}

// redactDSN keeps the shape of what was typed and hides the secret.
//
// A rejected dsn must stay recognisable, but it may be a password: the scheme
// and a plain user name survive; everything else is masked.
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
	// A user name containing '@' is far more likely to be a password somebody
	// pasted; printing its prefix would leak half a secret. Keep ordinary
	// `user:password` recognisable, mask the rest.
	if colon := strings.Index(userinfo, ":"); colon > 0 && !strings.Contains(userinfo[:colon], "@") {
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
	if err := checkMySQLURLCredentials(raw); err != nil {
		return remoteSpec{}, err
	}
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
	// The form cannot produce unix(...); accepting it would make an authenticated
	// registration a local socket probe.
	if !strings.HasPrefix(strings.ToLower(cfg.Net), "tcp") {
		return remoteSpec{}, coded(CodeDSNInvalid, "mysql dsn must connect over tcp (host:port)")
	}
	if hasDSNControl(cfg.User, cfg.Passwd, cfg.DBName, cfg.Addr) {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn contains control characters")
	}
	if cfg.MultiStatements || cfg.AllowAllFiles || cfg.AllowOldPasswords ||
		cfg.AllowCleartextPasswords || cfg.AllowFallbackToPlaintext {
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
	// Refuse pgx's local-file settings before it opens any of them.
	if postgresReadsLocalFile(raw) {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must not use local-file settings")
	}
	cfg, err := pgx.ParseConfig(raw)
	if err != nil {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is invalid")
	}
	if strings.TrimSpace(cfg.Database) == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must name a database")
	}
	if postgresUsesSocket(cfg) {
		return remoteSpec{}, coded(CodeDSNInvalid, "unix socket connections are not supported")
	}
	if hasDSNControl(cfg.User, cfg.Password, cfg.Database, cfg.Host) {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn contains control characters")
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "default_transaction_read_only") ||
		strings.Contains(lower, "options=") && strings.Contains(lower, "read_only") ||
		postgresReadOnlyOverride(cfg) {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must not override read-only session settings")
	}
	return remoteSpec{engine: enginePostgres, secretDSN: raw, redacted: redactedPostgresDSN(cfg)}, nil
}

// hasDSNControl keeps line breaks out of the one-line secret file.
func hasDSNControl(values ...string) bool {
	for _, value := range values {
		if strings.ContainsAny(value, "\r\n\x00") {
			return true
		}
	}
	return false
}

// postgresReadOnlyOverride reads the decoded runtime parameters as well as the
// raw string: percent-encoded keys would otherwise hide an override.
func postgresReadOnlyOverride(cfg *pgx.ConnConfig) bool {
	for name, value := range cfg.RuntimeParams {
		switch strings.ToLower(name) {
		case "default_transaction_read_only":
			if !isOn(value) {
				return true
			}
		case "options":
			if strings.Contains(strings.ToLower(value), "read_only") {
				return true
			}
		}
	}
	return false
}

func isOn(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "true", "1", "yes":
		return true
	default:
		return false
	}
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
		if !strings.HasPrefix(strings.ToLower(cfg.Net), "tcp") {
			return dialInfo{}, coded(CodeDSNInvalid, "mysql dsn must use tcp(host:port)")
		}
		host, port, err := net.SplitHostPort(cfg.Addr)
		if err != nil {
			return dialInfo{}, coded(CodeDSNInvalid, "mysql dsn must use tcp(host:port)")
		}
		return dialInfo{Host: host, Port: port, User: cfg.User, Database: cfg.DBName, Password: cfg.Passwd}, nil
	case enginePostgres:
		if postgresReadsLocalFile(raw) {
			return dialInfo{}, coded(CodeDSNInvalid, "dsn must not use local-file settings")
		}
		cfg, err := pgx.ParseConfig(strings.TrimSpace(raw))
		if err != nil || cfg.Database == "" {
			return dialInfo{}, coded(CodeDSNInvalid, "dsn is invalid")
		}
		return dialInfo{Host: cfg.Host, Port: strconv.Itoa(int(cfg.Port)), User: cfg.User, Database: cfg.Database, Password: cfg.Password}, nil
	default:
		return dialInfo{}, coded(CodeEngine, "database engine is not supported")
	}
}
