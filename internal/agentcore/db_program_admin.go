package agentcore

// P9-2 §3.1.1: how an installed database program gets a working admin DSN.
//
// The install hook asks four sources, in order, and stores the first connection
// it can actually verify:
//
//  1. the app package's own connection string, `<data>/admin.dsn`;
//  2. the app package's generated superuser password, `<data>/root.pass` on
//     MariaDB and `<data>/postgres.pass` on PostgreSQL;
//  3. the engine's local auth as the account the agent runs as, then as the
//     panel's service account, then as the engine superuser (unix_socket on
//     MariaDB, peer/trust on PostgreSQL);
//  4. nothing.
//
// "Verifies" is the important word: a candidate is only stored after a real
// login (db_program_verify.go), and a failed login is a skip rather than a
// failed install. Source 4 is a normal outcome (a package that password-protects
// root and creates no admin file); the program card then reports
// admin_connection="required" and the explicit initialize action takes the
// operator's credential instead.
//
// No password is generated or reset here. Rotating an engine superuser at
// install time without a proven plan would lock a running server out, and the
// packages own that initialization (plan 09 §2.4). The credential lifecycle is
// therefore "obtain and verify", never "guess".
//
// This file deliberately has no net/http import (lint-arch rule 10 keeps
// transport and SQL apart) and never puts a DSN into an error or a log line.

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const (
	// databaseAdminVerifyTimeout bounds one candidate login. A local socket
	// answers in milliseconds; a TCP candidate that hangs on a closed port must
	// not hold the install job for a minute.
	databaseAdminVerifyTimeout = 4 * time.Second
	// databaseProgramDocumentDB is the maintenance database a PostgreSQL admin
	// DSN connects to. It exists in every cluster, so a candidate is never
	// refused only because the app has no database yet.
	databaseProgramDocumentDB = "postgres"
	// databaseProgramServiceUser is the account the panel and its jobs are
	// expected to run as; the fresh-install contract puts it in the engine's
	// shared group and creates a matching engine account.
	databaseProgramServiceUser = "saopanel"
	// databaseProgramCredentialDSN and databaseProgramCredentialPassword are the
	// two files a package may use to hand the installer its admin credential:
	// a complete connection string, or a bare password. They are the documented
	// contract, not a discovery heuristic.
	databaseProgramCredentialDSN      = "admin.dsn"
	databaseProgramCredentialPassword = "admin.pass"
)

// provisionAdminDSN asks the four sources and returns the first DSN that logs
// in. A false result is not an error; it is "this program needs the explicit
// initialize action".
func (r *databaseProgramRegistrar) provisionAdminDSN(ctx context.Context,
	app manifest.Manifest, engine databaserepo.Engine,
	endpoint databaseProgramEndpoint) (string, bool) {
	dataDir := databaseProgramDataDir(r.root, app.ID)
	if dsn, ok := r.packageAdminDSN(ctx, engine, endpoint, dataDir); ok {
		return dsn, true
	}
	for _, dsn := range candidateAdminDSNs(engine, endpoint) {
		if err := r.verify(ctx, engine, dsn); err == nil {
			return dsn, true
		}
	}
	return "", false
}

// packageAdminDSN reads the two credential files an app package may ship. A
// complete DSN wins over a bare password because it carries the host, socket
// and TLS choice the package itself made.
func (r *databaseProgramRegistrar) packageAdminDSN(ctx context.Context,
	engine databaserepo.Engine, endpoint databaseProgramEndpoint, dataDir string) (string, bool) {
	path := filepath.Join(dataDir, databaseProgramCredentialDSN)
	if dsn, ok := readDatabaseProgramCredential(path); ok {
		if validateDatabaseProgramDSN(engine, dsn) == nil && r.verify(ctx, engine, dsn) == nil {
			return dsn, true
		}
		r.log.Info("database program registration: the package DSN was refused",
			"dir", dataDir, "engine", string(engine))
	}
	superuser, ok := databaseProgramRootAccount(engine)
	if !ok {
		return "", false
	}
	for _, name := range []string{superuser + ".pass", databaseProgramCredentialPassword} {
		password, ok := readDatabaseProgramCredential(filepath.Join(dataDir, name))
		if !ok {
			continue
		}
		dsn := buildAdminDSN(engine, superuser, password, endpoint)
		if dsn != "" && r.verify(ctx, engine, dsn) == nil {
			return dsn, true
		}
	}
	return "", false
}

// candidateAdminDSNs are the passwordless local-auth shapes worth trying, in
// the order of who uses the stored DSN: the agent's own account (management),
// the panel's service account (jobs), then the engine's superuser.
func candidateAdminDSNs(engine databaserepo.Engine, endpoint databaseProgramEndpoint) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 6)
	for _, user := range databaseProgramAdminUsers(engine) {
		dsn := buildAdminDSN(engine, user, "", endpoint)
		if dsn == "" || seen[dsn] {
			continue
		}
		seen[dsn] = true
		out = append(out, dsn)
	}
	return out
}

// databaseProgramAdminUsers is the candidate account list: the OS user the
// agent runs as (the one local auth will map), the panel's service account, and
// the engine's superuser.
func databaseProgramAdminUsers(engine databaserepo.Engine) []string {
	superuser, _ := databaseProgramRootAccount(engine)
	users := []string{currentOSUser(), databaseProgramServiceUser, superuser}
	out := make([]string, 0, len(users))
	seen := map[string]bool{}
	for _, user := range users {
		user = strings.TrimSpace(user)
		if user == "" || seen[user] {
			continue
		}
		seen[user] = true
		out = append(out, user)
	}
	return out
}

// currentOSUser is the account the agent process runs as, or "" when the host
// lookups fail. It is a user name, never a password.
func currentOSUser() string {
	u, err := user.Current()
	if err != nil || u == nil {
		return ""
	}
	return strings.TrimSpace(u.Username)
}

// databaseProgramRootAccount names the engine superuser and its default port.
func databaseProgramRootAccount(engine databaserepo.Engine) (string, bool) {
	switch engine {
	case databaserepo.EngineMariaDB:
		return databaseRootAccountMariaDB, true
	case databaserepo.EnginePostgreSQL:
		return databaseRootAccountPostgres, true
	default:
		return "", false
	}
}

// buildAdminDSN turns an account and optional password into the engine's
// connection string for this endpoint. The password is escaped by the driver's
// own formatter (MariaDB) or url.Values (PostgreSQL), so a generated or pasted
// value cannot change the shape of the DSN.
func buildAdminDSN(engine databaserepo.Engine, user, password string,
	endpoint databaseProgramEndpoint) string {
	switch engine {
	case databaserepo.EngineMariaDB:
		return mariaDBAdminDSN(user, password, endpoint)
	case databaserepo.EnginePostgreSQL:
		return postgresAdminDSN(user, password, endpoint)
	default:
		return ""
	}
}

// mariaDBAdminDSN prefers the socket the engine actually created and falls back
// to loopback TCP.
func mariaDBAdminDSN(user, password string, endpoint databaseProgramEndpoint) string {
	if strings.TrimSpace(user) == "" {
		return ""
	}
	cfg := mysql.NewConfig()
	cfg.User = user
	cfg.Passwd = password
	cfg.Timeout = databaseAdminVerifyTimeout
	switch {
	case endpoint.socketFile != "":
		cfg.Net, cfg.Addr = "unix", endpoint.socketFile
	case endpoint.port > 0:
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(endpoint.host, strconv.Itoa(endpoint.port))
	default:
		return ""
	}
	return cfg.FormatDSN()
}

// postgresAdminDSN builds a URL so every value (including a password with
// spaces or quotes) is escaped by net/url. A socket directory goes into the
// query's host parameter, which libpq treats as a unix socket directory.
func postgresAdminDSN(user, password string, endpoint databaseProgramEndpoint) string {
	if strings.TrimSpace(user) == "" {
		return ""
	}
	query := url.Values{}
	query.Set("user", user)
	query.Set("dbname", databaseProgramDocumentDB)
	query.Set("sslmode", "disable")
	query.Set("connect_timeout", strconv.Itoa(int(databaseAdminVerifyTimeout/time.Second)))
	if password != "" {
		query.Set("password", password)
	}
	u := url.URL{Scheme: "postgres", Path: "/" + databaseProgramDocumentDB, RawQuery: query.Encode()}
	switch {
	case endpoint.socketDir != "":
		query.Set("host", endpoint.socketDir)
		if endpoint.port > 0 {
			query.Set("port", strconv.Itoa(endpoint.port))
		}
		u.RawQuery = query.Encode()
	case endpoint.port > 0:
		u.Host = net.JoinHostPort(endpoint.host, strconv.Itoa(endpoint.port))
	default:
		return ""
	}
	return u.String()
}

// programEndpointFromRequest builds the endpoint an explicit initialize action
// supplied, so the stored DSN and the row's listen value describe the same
// address. The socket path must be absolute and cannot walk upwards: it becomes
// a file name inside a secret, and a relative one would depend on the caller's
// working directory.
func programEndpointFromRequest(engine databaserepo.Engine,
	socket, host string, port int) (databaseProgramEndpoint, error) {
	endpoint := databaseProgramEndpoint{engine: engine, host: "127.0.0.1", port: port}
	if socket = strings.TrimSpace(socket); socket != "" {
		if !filepath.IsAbs(socket) || strings.Contains(socket, "..") ||
			strings.ContainsAny(socket, "\x00\r\n") {
			return databaseProgramEndpoint{}, errors.New("socket must be an absolute path without '..'")
		}
		clean := filepath.Clean(socket)
		// PostgreSQL's socket parameter is a directory; MariaDB's is the file.
		// Accept either spelling for PostgreSQL: the engine file name carries
		// the port, so a bare directory keeps the requested port.
		if engine == databaserepo.EnginePostgreSQL &&
			!strings.HasPrefix(filepath.Base(clean), ".s.PGSQL.") {
			endpoint.socketDir = clean
			if endpoint.port == 0 {
				endpoint.port = databaseProgramPort(manifest.Manifest{}, engine)
			}
			return endpoint, nil
		}
		return endpoint.withSocket(clean), nil
	}
	if host = strings.TrimSpace(host); host != "" {
		if strings.ContainsAny(host, " \t\r\n\x00/@") {
			return databaseProgramEndpoint{}, errors.New("host is not a plain host name or address")
		}
		endpoint.host = host
	}
	if endpoint.port == 0 {
		endpoint.port = databaseProgramPort(manifest.Manifest{}, engine)
	}
	if endpoint.port < 0 || endpoint.port > 65535 {
		return databaseProgramEndpoint{}, errors.New("port must be 1..65535")
	}
	if endpoint.port == 0 {
		return databaseProgramEndpoint{}, errors.New("a socket or a host with a port is required")
	}
	return endpoint, nil
}

// dsnForProgramRequest is the explicit action's connection string: a supplied
// DSN is used verbatim after its shape is checked, otherwise user/password and
// the endpoint build one.
func dsnForProgramRequest(engine databaserepo.Engine,
	in agentapi.DatabaseProgramAdminConnection) (string, databaseProgramEndpoint, error) {
	if dsn := strings.TrimSpace(in.DSN); dsn != "" {
		if err := validateDatabaseProgramDSN(engine, dsn); err != nil {
			return "", databaseProgramEndpoint{}, err
		}
		// The row's listen must describe the same address the verified DSN
		// uses; a pasted DSN is parsed, never guessed from the app tree.
		return dsn, endpointFromAdminDSN(engine, dsn), nil
	}
	endpoint, err := programEndpointFromRequest(engine, in.Socket, in.Host, in.Port)
	if err != nil {
		return "", databaseProgramEndpoint{}, err
	}
	user := strings.TrimSpace(in.User)
	if user == "" {
		return "", databaseProgramEndpoint{}, errors.New("user is required")
	}
	if err := validateProgramAdminPassword(in.Password); err != nil {
		return "", databaseProgramEndpoint{}, err
	}
	dsn := buildAdminDSN(engine, user, in.Password, endpoint)
	if dsn == "" {
		return "", databaseProgramEndpoint{}, errors.New("the engine needs a socket or a port")
	}
	return dsn, endpoint, nil
}

// endpointFromAdminDSN reads the listen address back out of a connection
// string, so the row and the credential cannot disagree about where the engine
// is. An unparsable or addressless DSN yields an empty endpoint, which keeps the
// existing listen value rather than blanking it.
func endpointFromAdminDSN(engine databaserepo.Engine, dsn string) databaseProgramEndpoint {
	endpoint := databaseProgramEndpoint{engine: engine}
	switch engine {
	case databaserepo.EngineMariaDB:
		cfg, err := parseMariaDBDSN(dsn)
		if err != nil {
			return endpoint
		}
		if cfg.Net == "unix" {
			endpoint.socketFile = cfg.Addr
			return endpoint
		}
		host, port := splitAdminDSNAddr(cfg.Addr)
		endpoint.host, endpoint.port = host, port
	case databaserepo.EnginePostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return endpoint
		}
		if strings.HasPrefix(cfg.Host, "/") {
			endpoint.socketDir = cfg.Host
			endpoint.port = int(cfg.Port)
			return endpoint
		}
		endpoint.host, endpoint.port = cfg.Host, int(cfg.Port)
	}
	return endpoint
}

// splitAdminDSNAddr splits "host:port" without failing on an address that has
// no port: the engine's own default is the caller's business, not this parser's.
func splitAdminDSNAddr(addr string) (string, int) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.TrimSpace(addr), 0
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return host, 0
	}
	return host, port
}

// validateProgramAdminPassword checks only what could break a connection
// string. It is not the "new password" policy: the action may adopt an account
// whose password predates this panel, so a short one is the operator's choice.
func validateProgramAdminPassword(password string) error {
	switch {
	case password == "":
		return errors.New("password is required")
	case len(password) > 256:
		return errors.New("password is longer than 256 bytes")
	case strings.ContainsRune(password, '\x00') || strings.ContainsAny(password, "\r\n"):
		return errors.New("password must not contain NUL or a newline")
	}
	return nil
}
