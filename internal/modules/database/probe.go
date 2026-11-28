package database

// Testing a connection before registering it.
//
// The registration form used to be one text field, and the operator had to get a
// dsn's punctuation right blind. The structured form builds the string from
// fields, and this is what its "test" button calls: parse, connect, ask who the
// server is, and report — without writing anything. Nothing here is stored, and
// the answer carries no version of the secret.

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProbeInput is what the form sends. A non-empty DSN wins over the fields; the
// fields exist so that the common case never needs the syntax.
type ProbeInput struct {
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	DSN      string `json:"dsn,omitempty"`
}

// ProbeResult is what the form shows next to the status dot.
type ProbeResult struct {
	OK       bool   `json:"ok"`
	Version  string `json:"version,omitempty"`
	Redacted string `json:"redacted,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
}

// DSN composes a driver dsn from the structured fields. Credentials and the
// database are percent-encoded: the URL is a transport shape, not the password,
// and an unescaped '@' or '#' would silently move the host boundary.
func (in ProbeInput) DSNString() string {
	if strings.TrimSpace(in.DSN) != "" {
		return strings.TrimSpace(in.DSN)
	}
	host := strings.TrimSpace(in.Host)
	port := strings.TrimSpace(in.Port)
	if port == "" {
		port = defaultPort(in.Engine)
	}
	if host == "" || strings.TrimSpace(in.Database) == "" {
		return ""
	}
	addr := joinHostPort(host, port)
	// The URL form is what the form shows and what the panel documents;
	// parseRemoteDSN turns it into the driver's own syntax.
	scheme := "mysql"
	if strings.EqualFold(strings.TrimSpace(in.Engine), enginePostgres) {
		scheme = "postgres"
	}
	user := strings.TrimSpace(in.User)
	cred := ""
	if user != "" || in.Password != "" {
		cred = url.UserPassword(user, in.Password).String() + "@"
	}
	return scheme + "://" + cred + addr + "/" + url.PathEscape(strings.TrimSpace(in.Database))
}

func defaultPort(engine string) string {
	if engine == enginePostgres {
		return "5432"
	}
	return "3306"
}

// postgresReadsLocalFile catches settings that make pgx read a panel-local path
// before any config reaches this package: passfile, service files and TLS
// key/cert files. The probe is an authenticated arbitrary-host connection, so
// the read must be refused on the raw string, before pgx.ParseConfig runs.
func postgresReadsLocalFile(raw string) bool {
	local := []string{"passfile", "service", "servicefile", "sslkey", "sslcert", "sslrootcert", "sslpassword"}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		for key := range u.Query() {
			for _, name := range local {
				if strings.EqualFold(key, name) {
					return true
				}
			}
		}
		return false
	}
	lower := strings.ToLower(raw)
	for _, name := range local {
		if idx := strings.Index(lower, name); idx >= 0 &&
			strings.HasPrefix(strings.TrimLeft(lower[idx+len(name):], " \t"), "=") {
			return true
		}
	}
	return false
}

// postgresUsesSocket reports a Unix socket, including a fallback in a
// multi-host dsn: the form only ever produces host:port, and a socket would
// make the panel connect with its own OS credentials.
func postgresUsesSocket(cfg *pgx.ConnConfig) bool {
	if strings.HasPrefix(cfg.Host, "/") {
		return true
	}
	for _, fallback := range cfg.Fallbacks {
		if strings.HasPrefix(fallback.Host, "/") {
			return true
		}
	}
	return false
}

// probeTimeout bounds the whole test, not just each dial: a server that accepts
// the connection and then stalls must not keep the button spinning forever.
const probeTimeout = 15 * time.Second

// Probe opens the connection, checks that it is read-only, and names the server.
// The registration runs exactly the same three steps, so a probe that passes is
// a registration that will pass.
func (m *Module) Probe(ctx context.Context, in ProbeInput) ProbeResult {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	engine := strings.ToLower(strings.TrimSpace(in.Engine))
	if engine == "" {
		engine = engineMySQL
	}
	if !supportedEngine(engine) || engine == engineSQLite {
		return ProbeResult{Code: CodeEngine, Message: "database engine is not supported"}
	}
	dsn := in.DSNString()
	if dsn == "" {
		return ProbeResult{Code: CodeDSNInvalid, Message: "host and database are required"}
	}
	spec, err := parseRemoteDSN(engine, dsn)
	if err != nil {
		res := failure(err)
		m.auditProbe(ctx, engine, "", res.Code, false)
		return res
	}
	result := ProbeResult{Redacted: spec.redacted}
	if err := m.probeRemote(ctx, spec); err != nil {
		res := failure(err)
		res.Redacted = spec.redacted
		m.auditProbe(ctx, engine, spec.redacted, res.Code, false)
		return res
	}
	if version, err := m.remoteVersion(ctx, spec); err == nil {
		result.Version = version
	}
	result.OK = true
	m.auditProbe(ctx, engine, spec.redacted, "", true)
	return result
}

// auditProbe records every attempt, not only the successful ones: a probe is an
// authenticated request to make the panel connect somewhere, and the failures
// are the interesting half. target is already redacted; a parse failure has no
// safe target and passes "".
func (m *Module) auditProbe(ctx context.Context, engine, target, code string, ok bool) {
	extra := map[string]any{"ok": ok}
	if target != "" {
		extra["target"] = target
	}
	if code != "" {
		extra["code"] = code
	}
	m.audit(ctx, "database.probe", "-", engine, extra)
}

// remoteVersion asks the server to identify itself. A failure here is not a
// failed probe: the connection already worked.
func (m *Module) remoteVersion(ctx context.Context, spec remoteSpec) (string, error) {
	s, err := openRemoteSpec(ctx, spec)
	if err != nil {
		return "", err
	}
	defer s.Close()
	var version string
	if err := s.conn.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return "", err
	}
	return strings.TrimSpace(version), nil
}

func failure(err error) ProbeResult {
	var codedErr *Error
	if errors.As(err, &codedErr) {
		return ProbeResult{Code: codedErr.CodeName, Message: codedErr.Msg}
	}
	return ProbeResult{Code: codeOf(err), Message: "database operation failed"}
}
