package agentcore

// P4d-5: the credential and archive half of the database dump executor. The
// registry keeps only a SecretRef; this file resolves that reference, parses the
// engine's DSN, stages the password as a 0600 file for the child, and hashes the
// finished archive. No error text here echoes a credential.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	mysql "github.com/go-sql-driver/mysql"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/protocol"
)

// withPassword stages a 0600 file for the child and returns its removal as the
// cleanup. The file name is random and the value is never logged.
func (d *databaseDumper) withPassword(run *protocol.DatabaseRun,
	password string) (*protocol.DatabaseRun, func(), error) {
	secret, err := d.stageSecret(password)
	if err != nil {
		return nil, func() {}, err
	}
	run.Secret = secret
	return run, func() { _ = os.Remove(secret) }, nil
}

// serverDSN reads the admin DSN from the server's SecretRef file. A relative
// reference is resolved under the agent root and must not leave it.
func (d *databaseDumper) serverDSN(srv databaserepo.Server) (string, error) {
	ref := strings.TrimSpace(srv.SecretRef)
	if ref == "" {
		return "", fmt.Errorf("database_dump: server %s has no stored admin DSN", srv.ID)
	}
	path, err := d.secretPath(ref)
	if err != nil {
		return "", err
	}
	raw, err := d.readFile(path)
	if err != nil {
		return "", fmt.Errorf("database_dump: read the DSN of server %s: %w", srv.ID, err)
	}
	dsn := strings.TrimSpace(string(raw))
	if dsn == "" {
		return "", fmt.Errorf("database_dump: the DSN of server %s is empty", srv.ID)
	}
	return dsn, nil
}

// secretPath resolves a stored reference. Absolute references (older rows and
// tests) are used as they are; relative ones are always under the root.
func (d *databaseDumper) secretPath(ref string) (string, error) {
	if filepath.IsAbs(ref) {
		return filepath.Clean(ref), nil
	}
	path := filepath.Join(d.root, filepath.FromSlash(ref))
	rel, err := filepath.Rel(d.root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("database_dump: the stored DSN reference leaves the agent root")
	}
	return path, nil
}

// sqliteSource resolves the file a sqlite server points at. A stored DSN is
// tried first (sqlite://, file: or a plain path); the listen field is the
// fallback a hand-registered row uses.
func (d *databaseDumper) sqliteSource(srv databaserepo.Server) (string, error) {
	if strings.TrimSpace(srv.SecretRef) != "" {
		dsn, err := d.serverDSN(srv)
		if err != nil {
			return "", err
		}
		if path, ok := sqlitePathFromDSN(dsn); ok {
			return path, nil
		}
		return "", fmt.Errorf(
			"database_dump: the DSN of sqlite server %s does not name an absolute file", srv.ID)
	}
	if path := strings.TrimSpace(srv.Listen); filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return "", fmt.Errorf(
		"database_dump: sqlite server %s names no database file; register a DSN or an absolute listen path",
		srv.ID)
}

// sqlitePathFromDSN extracts an absolute file path from the shapes a sqlite DSN
// can take. Only the path component is used; query flags are ignored.
func sqlitePathFromDSN(dsn string) (string, bool) {
	value := strings.TrimSpace(dsn)
	lower := strings.ToLower(value)
	for _, prefix := range []string{"sqlite://", "sqlite:", "file:"} {
		if strings.HasPrefix(lower, prefix) {
			value = value[len(prefix):]
			break
		}
	}
	if i := strings.IndexByte(value, '?'); i >= 0 {
		value = value[:i]
	}
	if decoded, err := url.PathUnescape(value); err == nil {
		value = decoded
	}
	if !filepath.IsAbs(value) {
		return "", false
	}
	return filepath.Clean(value), true
}

// parseMariaDBDSN accepts the driver form and the URL form, then hands the
// result to the driver's parser. The error text is fixed: a parser error can
// quote the DSN, which contains the password.
func parseMariaDBDSN(dsn string) (*mysql.Config, error) {
	dsn = strings.TrimSpace(dsn)
	lower := strings.ToLower(dsn)
	if strings.HasPrefix(lower, "mysql://") || strings.HasPrefix(lower, "mariadb://") {
		converted, err := mysqlURLDSN(dsn)
		if err != nil {
			return nil, err
		}
		dsn = converted
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, errors.New(
			"database_dump: the stored DSN is not a MariaDB connection string")
	}
	return cfg, nil
}

// mysqlURLDSN converts mysql://user:pass@host:port/db into the driver's form.
// The query string is deliberately dropped: a backup needs the connection, not
// the panel's TLS or timeout options.
func mysqlURLDSN(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("database_dump: the stored DSN is not a MariaDB URL")
	}
	cfg := mysql.NewConfig()
	cfg.Net, cfg.Addr = "tcp", u.Host
	if u.User != nil {
		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()
	}
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	return cfg.FormatDSN(), nil
}

// firstTool returns the absolute path of the first client found on PATH. A
// missing client is a planning failure: the child would report the same thing
// after it started a scope.
func (d *databaseDumper) firstTool(names ...string) (string, error) {
	for _, name := range names {
		if path, err := d.lookPath(name); err == nil && path != "" {
			return path, nil
		}
	}
	return "", fmt.Errorf("database_dump: no dump client found on PATH (tried %s)",
		strings.Join(names, ", "))
}

// splitDatabaseAddr splits the driver's host:port. A bare host keeps the
// engine's default port.
func splitDatabaseAddr(addr, fallback string) (string, string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, fallback
	}
	if port == "" {
		port = fallback
	}
	return host, port
}

// stageDatabasePassword writes the password to a 0600 temp file the child can
// read. os.CreateTemp already uses 0600; the chmod makes that explicit.
func stageDatabasePassword(password string) (string, error) {
	file, err := os.CreateTemp("", "saopanel-database-*.pass")
	if err != nil {
		return "", fmt.Errorf("database_dump: stage the password: %w", err)
	}
	name := file.Name()
	if err := file.Chmod(0o600); err != nil {
		return "", discardStagedPassword(file, name, err)
	}
	if _, err := file.WriteString(password); err != nil {
		return "", discardStagedPassword(file, name, err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("database_dump: close the staged password: %w", err)
	}
	return name, nil
}

func discardStagedPassword(file *os.File, name string, err error) error {
	_ = file.Close()
	_ = os.Remove(name)
	return fmt.Errorf("database_dump: stage the password: %w", err)
}

// databaseArchiveFacts streams the archive once: its size and SHA-256 are the
// row's proof that a download matches what the job wrote.
func databaseArchiveFacts(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}
