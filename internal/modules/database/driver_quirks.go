package database

// Driver quirks that are not ours to fix but are ours to survive.
//
// MySQL and MariaDB share a wire protocol and disagree about the name of a
// session variable, the columns of mysql.user and the argument escaping of a
// pair of DDL statements. The differences belong in one place, not in the
// middle of a probe: every one of them that was written inline has already
// shipped as a database_error against the MariaDB this panel installs.

import (
	"context"
	"errors"
	"strconv"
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

// mysqlUsersQuery is the account list for one MySQL-family server, and whether
// the statement returns account_locked.
//
// MariaDB's mysql.user is a view over global_priv and has no account_locked
// column: that arrived with MySQL 5.7. Asking for it on MariaDB fails with 1054
// (unknown column), which remoteError cannot classify, so a working MariaDB
// answers the whole user list with database_error.
func mysqlUsersQuery(mariaDB bool) (query string, hasLocked bool) {
	const columns = `User, Host, plugin`
	// mariadb.sys is MariaDB's own internal account, like mysql.sys on MySQL:
	// both names are filtered on both servers because neither one is a user
	// somebody would manage, and the missing one costs nothing.
	const filter = `WHERE User NOT IN ('mysql.sys','mysql.session','mysql.infoschema','mariadb.sys')
		ORDER BY User, Host`
	if mariaDB {
		return `SELECT ` + columns + ` FROM mysql.user ` + filter, false
	}
	return `SELECT ` + columns + `, account_locked FROM mysql.user ` + filter, true
}

// sessionTimeoutSQL is the one place that knows the two names of the
// per-statement timeout: MySQL's MAX_EXECUTION_TIME counts milliseconds,
// MariaDB's max_statement_time counts seconds.
func sessionTimeoutSQL(mariaDB bool, seconds int) string {
	if mariaDB {
		return "SET SESSION max_statement_time=" + strconv.Itoa(seconds)
	}
	return "SET SESSION MAX_EXECUTION_TIME=" + strconv.Itoa(seconds*1000)
}

// mysqlErrno returns the server error number, or 0 for anything else.
func mysqlErrno(err error) int {
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return int(myErr.Number)
	}
	return 0
}

// isUnknownVariable reports MySQL/MariaDB's "Unknown system variable" (1193).
// Any other error is a real failure and must not be swallowed.
func isUnknownVariable(err error) bool {
	return mysqlErrno(err) == 1193
}

func mysqlError(err error) error {
	myErr := mysqlErrno(err)
	if myErr == 0 {
		return nil
	}
	switch myErr {
	case 1045, 1698:
		return coded(CodeAuthFailed, "database authentication failed")
	case 1007:
		return coded(CodeExists, "database already exists")
	case 1049:
		return coded(CodeDatabaseNotFound, "database does not exist")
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
