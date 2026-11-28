package database

// Admin DSNs: the one credential that is allowed to write.
//
// Registration is tcp-only on purpose — a pasted unix(...) would turn an
// authenticated registration into a probe of a socket the panel owns. The admin
// gate has the opposite need: the server the panel installed itself listens on a
// socket under paths.RunDir() and nowhere else. So the socket shape exists here,
// next to the parse rules, and it is allowed only inside that directory.

import (
	"path/filepath"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"saopanel/internal/paths"
)

// parseAdminDSN parses a typed or stored admin DSN: every shape registration
// accepts, plus the run-directory socket the one-click gate writes.
func parseAdminDSN(engine, raw string) (remoteSpec, error) {
	spec, err := parseRemoteDSN(engine, raw)
	if err == nil {
		return spec, nil
	}
	socketSpec, isSocket, socketErr := parseSocketAdminDSN(engine, raw)
	if !isSocket {
		return remoteSpec{}, err
	}
	if socketErr != nil {
		return remoteSpec{}, socketErr
	}
	return socketSpec, nil
}

// parseSocketAdminDSN reports (spec, true, nil) for a usable socket DSN,
// (zero, true, err) for a socket that was refused for a reason the caller should
// hear, and (zero, false, nil) when the value is not a socket at all.
func parseSocketAdminDSN(engine, raw string) (remoteSpec, bool, error) {
	switch engine {
	case engineMySQL:
		if !strings.Contains(strings.ToLower(raw), "unix(") {
			return remoteSpec{}, false, nil
		}
		return parseMySQLSocketAdmin(raw)
	case enginePostgres:
		return parsePostgresSocketAdmin(raw)
	default:
		return remoteSpec{}, false, nil
	}
}

func parseMySQLSocketAdmin(raw string) (remoteSpec, bool, error) {
	if err := checkDSNText(raw); err != nil {
		return remoteSpec{}, false, nil
	}
	cfg, err := mysql.ParseDSN(normalizeMySQLDSN(raw))
	if err != nil {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "admin dsn is invalid")
	}
	if !strings.HasPrefix(strings.ToLower(cfg.Net), "unix") {
		return remoteSpec{}, false, nil
	}
	if err := checkAdminSocket(cfg.Addr); err != nil {
		return remoteSpec{}, true, err
	}
	if cfg.DBName == "" {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "admin dsn must name a database")
	}
	if hasDSNControl(cfg.User, cfg.Passwd, cfg.DBName, cfg.Addr) {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "dsn contains control characters")
	}
	if cfg.MultiStatements || cfg.AllowAllFiles || cfg.AllowOldPasswords ||
		cfg.AllowCleartextPasswords || cfg.AllowFallbackToPlaintext {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "dsn contains unsafe options")
	}
	cfg.ParseTime = true
	cfg.Timeout = remoteConnectTimeout
	cfg.ReadTimeout = remoteConnectTimeout
	cfg.WriteTimeout = remoteConnectTimeout
	cfg.MultiStatements = false
	redacted := *cfg
	redacted.Passwd = "***"
	return remoteSpec{
		engine: engineMySQL, secretDSN: cfg.FormatDSN(), redacted: redacted.FormatDSN(),
	}, true, nil
}

func parsePostgresSocketAdmin(raw string) (remoteSpec, bool, error) {
	if checkDSNText(raw) != nil || postgresReadsLocalFile(raw) {
		return remoteSpec{}, false, nil
	}
	cfg, err := pgx.ParseConfig(strings.TrimSpace(raw))
	if err != nil || !postgresUsesSocket(cfg) {
		return remoteSpec{}, false, nil
	}
	if err := checkAdminSocket(cfg.Host); err != nil {
		return remoteSpec{}, true, err
	}
	if strings.TrimSpace(cfg.Database) == "" {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "admin dsn must name a database")
	}
	if hasDSNControl(cfg.User, cfg.Password, cfg.Database, cfg.Host) {
		return remoteSpec{}, true, coded(CodeDSNInvalid, "dsn contains control characters")
	}
	return remoteSpec{engine: enginePostgres, secretDSN: strings.TrimSpace(raw)}, true, nil
}

// checkAdminSocket keeps an admin session inside the directory this panel owns.
// A socket path is an address, not a secret, but it is the one address the
// panel will dial with the server's own administrative account.
func checkAdminSocket(addr string) error {
	runDir := filepath.Clean(paths.RunDir())
	path := filepath.Clean(strings.TrimSpace(addr))
	if !filepath.IsAbs(path) || path == runDir || !within(runDir, path) {
		return coded(CodeDSNInvalid,
			"admin dsn may only use a unix socket under "+runDir)
	}
	return nil
}
