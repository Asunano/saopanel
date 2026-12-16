package agentcore

// P9-2 §3.1.3: the one route that may change an engine's superuser password.
//
// Every other account write refuses root/postgres (protectedDatabaseUser): the
// panel's own recovery depends on those accounts existing. A deliberate reset is
// different from an accidental one, so it gets its own destructive route, its own
// confirm (the account name) and the database.password approval.
//
// The stored admin DSN is rewritten when it authenticated as the account being
// changed. Without that, a reset would lock the panel out of the server it just
// managed: the DSN still carries the old password. A DSN that authenticates as a
// different admin account is untouched.

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const (
	databaseRootAccountMariaDB  = "root"
	databaseRootAccountPostgres = "postgres"
)

// routeDatabaseRootPassword: POST only. The write gate mints the destructive
// database.password approval exactly as the account password route does.
func (s *APIServer) routeDatabaseRootPassword(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	s.routeDatabaseWrite(w, r, apiToolDatabasePassword, http.MethodPost, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDatabaseRootPassword(w, r, rid, serverID)
		})
}

// handleDatabaseRootPassword answers POST /v1/database/servers/{id}/root-password.
func (s *APIServer) handleDatabaseRootPassword(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	srv, ok := s.databaseUserServer(w, r, rid, serverID, true)
	if !ok {
		return
	}
	account, ok := databaseRootAccount(srv.Engine)
	if !ok {
		writeAPIError(w, http.StatusUnprocessableEntity, codeDatabaseUnsupported,
			msgDatabaseUnsupported, rid)
		return
	}
	var in agentapi.DatabaseRootPasswordChange
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	if strings.TrimSpace(in.Confirm) != account {
		writeConfirmError(w, rid, "confirm_mismatch", "confirm must equal "+account)
		return
	}
	if err := validateDatabasePassword(in.Password); err != nil {
		s.writeDatabaseUserError(w, rid, "reset root password", err)
		return
	}
	backend, ok := s.databaseUserBackend(w, rid, srv)
	if !ok {
		return
	}
	defer backend.Close()
	if err := backend.SetRootPassword(r.Context(), in.Password); err != nil {
		s.writeDatabaseUserError(w, rid, "reset root password", err)
		return
	}
	updated := s.rewriteAdminDSN(srv, account, in.Password)
	host := ""
	if srv.Engine == databaserepo.EngineMariaDB {
		host = "localhost"
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.DatabaseRootPasswordResult{
			Account: account, Host: host, DSNUpdated: updated,
		},
		RequestID: rid,
	})
}

// databaseRootAccount names the superuser of each engine.
func databaseRootAccount(engine databaserepo.Engine) (string, bool) {
	switch engine {
	case databaserepo.EngineMariaDB:
		return databaseRootAccountMariaDB, true
	case databaserepo.EnginePostgreSQL:
		return databaseRootAccountPostgres, true
	default:
		return "", false
	}
}

// rewriteAdminDSN replaces the stored DSN when it logged in as the account whose
// password just changed, and reports whether it did. A node without a secret
// store keeps the reset but reports false: there is no DSN to update. A failed
// rewrite is logged with the server id only, never the credential.
func (s *APIServer) rewriteAdminDSN(srv databaserepo.Server, account, password string) bool {
	if s.dbsecrets == nil || !s.dbsecrets.Has(srv.ID) {
		return false
	}
	dsn, err := s.databaseAdminDSN(srv.ID)
	if err != nil {
		return false
	}
	if databaseDSNUser(srv.Engine, dsn) != account {
		return false
	}
	rewritten, err := rewriteDatabaseDSNPassword(srv.Engine, dsn, account, password)
	if err != nil {
		s.log.Error("agent api: rewrite the admin DSN after a root reset failed",
			"server", srv.ID, "err", err)
		return false
	}
	if _, err := s.dbsecrets.Write(srv.ID, rewritten); err != nil {
		s.log.Error("agent api: store the rewritten admin DSN failed",
			"server", srv.ID, "err", err)
		return false
	}
	return true
}

// databaseDSNUser reports the account a DSN authenticates as, or "" when the DSN
// cannot be parsed. The value is a user name, never the password.
func databaseDSNUser(engine databaserepo.Engine, dsn string) string {
	switch engine {
	case databaserepo.EngineMariaDB:
		cfg, err := parseMariaDBDSN(dsn)
		if err != nil {
			return ""
		}
		return cfg.User
	case databaserepo.EnginePostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return ""
		}
		return cfg.User
	default:
		return ""
	}
}

// rewriteDatabaseDSNPassword returns a DSN that keeps the old connection shape
// and replaces the password of the given account.
func rewriteDatabaseDSNPassword(engine databaserepo.Engine, dsn, account, password string) (string, error) {
	switch engine {
	case databaserepo.EngineMariaDB:
		// Keep the URL form when the operator wrote one: its query string can
		// carry TLS or timeout options that FormatDSN would drop.
		trimmed := strings.TrimSpace(dsn)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "mysql://") || strings.HasPrefix(lower, "mariadb://") {
			cfg, err := parseMariaDBDSN(trimmed)
			if err != nil {
				return "", err
			}
			if cfg.User != account {
				return dsn, nil
			}
			u, err := url.Parse(trimmed)
			if err != nil || u.User == nil {
				return "", errors.New("dbroot: the MariaDB URL has no user info")
			}
			u.User = url.UserPassword(account, password)
			return u.String(), nil
		}
		cfg, err := parseMariaDBDSN(trimmed)
		if err != nil {
			return "", err
		}
		if cfg.User != account {
			return dsn, nil
		}
		cfg.Passwd = password
		return cfg.FormatDSN(), nil
	case databaserepo.EnginePostgreSQL:
		return rewritePostgresDSNPassword(dsn, account, password)
	default:
		return dsn, nil
	}
}

// rewritePostgresDSNPassword updates a URL or keyword DSN. A URL keeps every
// parameter; a keyword DSN keeps all fields and replaces only password=, so an
// sslmode or a socket host is not silently dropped.
func rewritePostgresDSNPassword(dsn, account, password string) (string, error) {
	trimmed := strings.TrimSpace(dsn)
	if u, err := url.Parse(trimmed); err == nil && u.Scheme != "" && u.Host != "" {
		cfg, parseErr := pgx.ParseConfig(trimmed)
		if parseErr != nil {
			return "", parseErr
		}
		if cfg.User != account {
			return dsn, nil
		}
		u.User = url.UserPassword(account, password)
		return u.String(), nil
	}
	cfg, err := pgx.ParseConfig(trimmed)
	if err != nil {
		return "", err
	}
	if cfg.User != account {
		return dsn, nil
	}
	return replacePostgresKeywordPassword(trimmed, password), nil
}

// postgresPasswordField matches password=value, quoted or bare. The replacement
// appends a correctly quoted field instead of trying to edit the old spelling.
var postgresPasswordField = regexp.MustCompile(`(?i)(^|\s)password\s*=\s*('(?:[^']|'')*'|[^\s]+)`)

// replacePostgresKeywordPassword removes every password field and appends the
// new one. Values are single-quoted with the libpq doubling rule.
func replacePostgresKeywordPassword(dsn, password string) string {
	cleaned := strings.TrimSpace(postgresPasswordField.ReplaceAllString(dsn, ""))
	field := "password='" + strings.ReplaceAll(password, "'", "''") + "'"
	if cleaned == "" {
		return field
	}
	return cleaned + " " + field
}
