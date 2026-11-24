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

func parseMySQLDSN(raw string) (remoteSpec, error) {
	cfg, err := mysql.ParseDSN(raw)
	if err != nil {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn is invalid")
	}
	if cfg.DBName == "" {
		return remoteSpec{}, coded(CodeDSNInvalid, "dsn must name a database")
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
