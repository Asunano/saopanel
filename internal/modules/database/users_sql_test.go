package database

import (
	"strings"
	"testing"
)

func TestPostgresAccountRejectsSystemPrefix(t *testing.T) {
	for _, user := range []string{"pg_user", "PG_User", "pg_"} {
		err := validateAccount(enginePostgres, user, "")
		if codeOf(err) != CodeUserInvalid {
			t.Fatalf("%s code = %s, want %s (%v)", user, codeOf(err), CodeUserInvalid, err)
		}
		if !strings.Contains(err.Error(), "pg_") || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("%s message = %q", user, err.Error())
		}
	}
	for _, user := range []string{"public", "app_role", "approle", "pg"} {
		if err := validateAccount(enginePostgres, user, ""); err != nil {
			t.Fatalf("%s rejected: %v", user, err)
		}
	}
}
