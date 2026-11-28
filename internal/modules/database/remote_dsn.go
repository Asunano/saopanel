package database

import (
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

func parseRemoteDSN(engine, raw string) (remoteSpec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is required for this engine")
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
func normalizeMySQLDSN(raw string) string {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	var trimmed string
	for _, scheme := range []string{"mysql://", "mariadb://"} {
		if strings.HasPrefix(lower, scheme) {
			trimmed = raw[len(scheme):]
			break
		}
	}
	if trimmed == "" {
		return raw
	}
	u, err := url.Parse("mysql://" + trimmed)
	if err != nil || u.Host == "" {
		return raw
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = u.Host
	if _, _, err := net.SplitHostPort(cfg.Addr); err != nil {
		cfg.Addr = net.JoinHostPort(cfg.Addr, "3306")
	}
	if u.User != nil {
		cfg.User = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			cfg.Passwd = pw
		}
	}
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	if u.RawQuery != "" {
		cfg.Params = map[string]string{}
		for k, v := range u.Query() {
			if len(v) > 0 {
				cfg.Params[k] = v[0]
			}
		}
	}
	return cfg.FormatDSN()
}

func parseMySQLDSN(raw string) (remoteSpec, error) {
	cfg, err := mysql.ParseDSN(normalizeMySQLDSN(raw))
	if err != nil {
		return remoteSpec{}, coded(CodeDSNInvalid,
			"dsn is invalid: use mysql://user:pass@host:3306/dbname, or user:pass@tcp(host:3306)/dbname")
	}
	if cfg.DBName == "" {
		return remoteSpec{}, coded(CodeDSNInvalid,
			"dsn must name a database: mysql://user:pass@host:3306/dbname")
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
