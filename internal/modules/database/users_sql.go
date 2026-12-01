package database

import (
	"regexp"
	"sort"
	"strings"
)

var (
	mysqlUserRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	mysqlHostRE = regexp.MustCompile(`^[A-Za-z0-9._%:-]{1,255}$`)
	pgRoleRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	identRE     = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
)

func validateAccount(engine, user, host string) error {
	if engine == engineMySQL {
		if !mysqlUserRE.MatchString(user) {
			return coded(CodeUserInvalid, "invalid MySQL user name")
		}
		if !mysqlHostRE.MatchString(host) {
			return coded(CodeUserInvalid, "invalid MySQL host")
		}
		return nil
	}
	if !pgRoleRE.MatchString(user) {
		return coded(CodeUserInvalid, "invalid PostgreSQL role name")
	}
	if strings.HasPrefix(strings.ToLower(user), "pg_") {
		return coded(CodeUserInvalid,
			"PostgreSQL role names beginning with pg_ are reserved for system roles")
	}
	return nil
}

func validateCatalogName(engine, name string) error {
	if engine == engineMySQL {
		if !identRE.MatchString(name) {
			return coded(CodeCatalogInvalid, "invalid MySQL database name")
		}
		return nil
	}
	if !pgRoleRE.MatchString(name) {
		return coded(CodeCatalogInvalid, "invalid PostgreSQL database name")
	}
	return nil
}

func normalizePrivileges(engine string, raw []string) ([]string, error) {
	allowed := mysqlPrivileges
	if engine == enginePostgres {
		allowed = pgPrivileges
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" || !allowed[p] {
			return nil, coded(CodeGrantInvalid, "privilege is not in the allowlist")
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, coded(CodeGrantInvalid, "at least one privilege is required")
	}
	sort.Strings(out)
	return out, nil
}

var mysqlPrivileges = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"CREATE": true, "DROP": true, "ALTER": true, "INDEX": true,
	"REFERENCES": true, "CREATE TEMPORARY TABLES": true, "LOCK TABLES": true,
	"EXECUTE": true, "CREATE VIEW": true, "SHOW VIEW": true,
	"CREATE ROUTINE": true, "ALTER ROUTINE": true, "EVENT": true, "TRIGGER": true,
}

var pgPrivileges = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"TRUNCATE": true, "REFERENCES": true, "TRIGGER": true,
}

type grantScope struct {
	Schema string
	Table  string
	All    bool
}

func parseGrantScope(engine, raw string) (grantScope, error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return grantScope{}, coded(CodeGrantInvalid, "scope must be db.table, db.* or schema.*")
	}
	if engine == engineMySQL {
		if !identRE.MatchString(parts[0]) {
			return grantScope{}, coded(CodeGrantInvalid, "invalid database in scope")
		}
		if parts[1] == "*" {
			return grantScope{Schema: parts[0], All: true}, nil
		}
		if !identRE.MatchString(parts[1]) {
			return grantScope{}, coded(CodeGrantInvalid, "invalid table in scope")
		}
		return grantScope{Schema: parts[0], Table: parts[1]}, nil
	}
	if !pgRoleRE.MatchString(parts[0]) {
		return grantScope{}, coded(CodeGrantInvalid, "invalid schema in scope")
	}
	if parts[1] == "*" {
		return grantScope{Schema: parts[0], All: true}, nil
	}
	if !pgRoleRE.MatchString(parts[1]) {
		return grantScope{}, coded(CodeGrantInvalid, "invalid table in scope")
	}
	return grantScope{Schema: parts[0], Table: parts[1]}, nil
}

func mysqlGrantSQL(verb, user, host, scope string, privileges []string) string {
	priv := strings.Join(privileges, ", ")
	target := mysqlIdent(scopeDatabase(scope)) + ".*"
	parts := strings.Split(scope, ".")
	if len(parts) == 2 && parts[1] != "*" {
		target = mysqlIdent(parts[0]) + "." + mysqlIdent(parts[1])
	}
	switch verb {
	case "GRANT":
		return "GRANT " + priv + " ON " + target + " TO " + mysqlAccount(user, host)
	default:
		return "REVOKE " + priv + " ON " + target + " FROM " + mysqlAccount(user, host)
	}
}

func pgGrantSQL(verb string, scope grantScope, role string, privileges []string) string {
	priv := strings.Join(privileges, ", ")
	target := "TABLE " + pgIdent(scope.Schema) + "." + pgIdent(scope.Table)
	if scope.All {
		target = "ALL TABLES IN SCHEMA " + pgIdent(scope.Schema)
	}
	prep := "GRANT "
	to := " TO "
	if verb == "REVOKE" {
		prep, to = "REVOKE ", " FROM "
	}
	return prep + priv + " ON " + target + to + pgIdent(role)
}

// pgDefaultPrivilegesSQL makes the same grant apply to tables created later by
// the connected role. PostgreSQL scopes default privileges by grantor; the UI
// says so instead of implying every future table in the schema is covered.
func pgDefaultPrivilegesSQL(verb, schema, role string, privileges []string) string {
	priv := strings.Join(privileges, ", ")
	prep, to := "GRANT ", " TO "
	if verb == "REVOKE" {
		prep, to = "REVOKE ", " FROM "
	}
	return "ALTER DEFAULT PRIVILEGES IN SCHEMA " + pgIdent(schema) +
		" " + prep + priv + " ON TABLES" + to + pgIdent(role)
}

func scopeDatabase(scope string) string {
	if i := strings.IndexByte(scope, '.'); i >= 0 {
		return scope[:i]
	}
	return scope
}

func mysqlAccount(user, host string) string {
	return mysqlLiteral(user) + "@" + mysqlLiteral(host)
}

func mysqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''") + "'"
}

func mysqlIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func pgIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func pgLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func mysqlCreateSQL(name string) string {
	return mysqlCreateSQLWithCharset(name, "utf8mb4")
}

func mysqlCreateSQLWithCharset(name, charset string) string {
	// charset comes from normalizeServerCharset's allowlist, not from the
	// request as typed, so this is the one harmless identifier concatenation.
	return "CREATE DATABASE " + mysqlIdent(name) +
		" CHARACTER SET " + charset + " COLLATE " + charset + "_unicode_ci"
}

func pgCreateSQL(name string) string {
	return "CREATE DATABASE " + pgIdent(name) + " ENCODING 'UTF8' TEMPLATE template0"
}

func mysqlDropSQL(name string) string {
	return "DROP DATABASE " + mysqlIdent(name)
}

func pgDropSQL(name string) string {
	return "DROP DATABASE " + pgIdent(name)
}

func mysqlPasswordSQL(user, host, password string) string {
	return "ALTER USER " + mysqlAccount(user, host) + " IDENTIFIED BY " + mysqlLiteral(password)
}

func pgPasswordSQL(role, password string) string {
	return "ALTER ROLE " + pgIdent(role) + " PASSWORD " + pgLiteral(password)
}

func systemDatabase(engine, name string) bool {
	lower := strings.ToLower(name)
	if engine == engineMySQL {
		switch lower {
		case "mysql", "information_schema", "performance_schema", "sys":
			return true
		}
		return false
	}
	switch lower {
	case "postgres", "template0", "template1":
		return true
	}
	return false
}
