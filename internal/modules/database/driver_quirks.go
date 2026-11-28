package database

// Driver quirks that are not ours to fix but are ours to survive.
//
// MySQL and MariaDB disagree about the name of a session variable, and only one
// of them is what this panel installs. The difference belongs in one place, not
// in the middle of a probe.

import (
	"context"
	"errors"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
)

// isMariaDB asks the server who it is, once per session.
func (s *remoteSession) isMariaDB(ctx context.Context) bool {
	if s.mariaDB != nil {
		return *s.mariaDB
	}
	var version string
	if err := s.conn.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		// Unknown is treated as MySQL: that is the stricter of the two, and a
		// wrong variable then fails visibly instead of silently doing nothing.
		return false
	}
	v := strings.Contains(strings.ToLower(version), "mariadb")
	s.mariaDB = &v
	return v
}

// isUnknownVariable reports MySQL/MariaDB's "Unknown system variable" (1193).
// Any other error is a real failure and must not be swallowed.
func isUnknownVariable(err error) bool {
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1193
	}
	return false
}

func mysqlError(err error) error {
	var myErr *mysql.MySQLError
	if !errors.As(err, &myErr) {
		return nil
	}
	switch myErr.Number {
	case 1045, 1698:
		return coded(CodeAuthFailed, "database authentication failed")
	case 1007:
		return coded(CodeExists, "database already exists")
	case 1044, 1142, 1227, 1370:
		return coded(CodePermission, "database permission denied")
	case 1146:
		return coded(CodeTableNotFound, "table not found")
	case 1205, 1317, 3024:
		return coded(CodeTimeout, "database operation timed out")
	case 1792:
		return coded(CodeReadOnly, "the database is read-only")
	case 1064:
		return coded(CodeQueryDenied, "query was rejected")
	case 2002, 2003, 2005, 2006, 2013:
		return coded(CodeUnreachable, "database is unreachable")
	default:
		return nil
	}
}
