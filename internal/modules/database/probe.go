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
	"strings"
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

// DSN composes a driver dsn from the structured fields.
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
	addr := host
	if port != "" {
		addr = host + ":" + port
	}
	// The URL form, because that is what the form shows and what the panel
	// documents; parseRemoteDSN turns it into the driver's own syntax. Composing
	// `user:pass@host:port/db` instead would look right and be rejected by the
	// driver, which wants `tcp(...)` around the address.
	scheme := "mysql"
	if strings.EqualFold(strings.TrimSpace(in.Engine), enginePostgres) {
		scheme = "postgres"
	}
	user := strings.TrimSpace(in.User)
	db := strings.TrimSpace(in.Database)
	if user == "" && in.Password == "" {
		return scheme + "://" + addr + "/" + db
	}
	return scheme + "://" + user + ":" + in.Password + "@" + addr + "/" + db
}

func defaultPort(engine string) string {
	if engine == enginePostgres {
		return "5432"
	}
	return "3306"
}

// Probe opens the connection, checks that it is read-only, and names the server.
// The registration runs exactly the same three steps, so a probe that passes is
// a registration that will pass.
func (m *Module) Probe(ctx context.Context, in ProbeInput) ProbeResult {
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
		return failure(err)
	}
	result := ProbeResult{Redacted: spec.redacted}
	if err := m.probeRemote(ctx, spec); err != nil {
		res := failure(err)
		res.Redacted = spec.redacted
		return res
	}
	if version, err := m.remoteVersion(ctx, spec); err == nil {
		result.Version = version
	}
	result.OK = true
	m.audit(ctx, "database.probe", "-", engine, map[string]any{"ok": true})
	return result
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
