package database

import (
	"errors"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

// The account list is the third MySQL/MariaDB divergence this module has hit,
// so the choice is a pure function with a test rather than an inline branch.
// MariaDB's mysql.user is a view over global_priv and has no account_locked
// column; asking for it fails with 1054 and the whole list becomes a
// database_error.
func TestMySQLUsersQueryFollowsServerFlavour(t *testing.T) {
	mysqlQuery, locked := mysqlUsersQuery(false)
	if !locked || !strings.Contains(mysqlQuery, "account_locked") {
		t.Fatalf("mysql query = %q locked=%v", mysqlQuery, locked)
	}
	mariaQuery, locked := mysqlUsersQuery(true)
	if locked || strings.Contains(mariaQuery, "account_locked") {
		t.Fatalf("mariadb query = %q locked=%v", mariaQuery, locked)
	}
	for _, query := range []string{mysqlQuery, mariaQuery} {
		if !strings.Contains(query, "User, Host, plugin") {
			t.Fatalf("query lost a column both servers have: %q", query)
		}
		if !strings.Contains(query, "FROM mysql.user") {
			t.Fatalf("query does not read mysql.user: %q", query)
		}
		if strings.Contains(query, "?") {
			t.Fatalf("query carries a placeholder; the columns are chosen here: %q", query)
		}
	}
}

// The per-statement timeout has two names and two units.
func TestSessionTimeoutSQL(t *testing.T) {
	cases := []struct {
		mariadb bool
		seconds int
		want    string
	}{
		{false, 5, "SET SESSION MAX_EXECUTION_TIME=5000"},
		{true, 5, "SET SESSION max_statement_time=5"},
		{false, 30, "SET SESSION MAX_EXECUTION_TIME=30000"},
		{true, 30, "SET SESSION max_statement_time=30"},
	}
	for _, tc := range cases {
		if got := sessionTimeoutSQL(tc.mariadb, tc.seconds); got != tc.want {
			t.Fatalf("sessionTimeoutSQL(%v, %d) = %q, want %q", tc.mariadb, tc.seconds, got, tc.want)
		}
	}
}

func TestMySQLErrorNumbers(t *testing.T) {
	if got := mysqlErrno(&mysql.MySQLError{Number: 1396}); got != 1396 {
		t.Fatalf("mysqlErrno = %d", got)
	}
	if got := mysqlErrno(errors.New("plain")); got != 0 {
		t.Fatalf("mysqlErrno on a plain error = %d", got)
	}
	if !isUnknownVariable(&mysql.MySQLError{Number: 1193}) {
		t.Fatal("1193 must read as an unknown variable")
	}
	if isUnknownVariable(&mysql.MySQLError{Number: 1054}) {
		t.Fatal("1054 is a missing column, not a missing variable")
	}
}
