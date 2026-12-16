package agentcore

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// TestAPIDatabaseRootPasswordReset proves the dedicated route reaches the
// backend's root setter, not the ordinary SetPassword, and answers the account.
func TestAPIDatabaseRootPasswordReset(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiWriteJSON(t, fx.s, fx.path("/root-password"), agentapi.DatabaseRootPasswordChange{
		Password: "n3w-Root-Pass!",
		Confirm:  "root",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	result := dataAs[agentapi.DatabaseRootPasswordResult](t, envelopeOf(t, rec))
	if result.Account != "root" {
		t.Fatalf("account = %q, want root", result.Account)
	}
	if fx.backend.rootPwd != "n3w-Root-Pass!" {
		t.Fatalf("root password recorded = %q", fx.backend.rootPwd)
	}
	if fx.backend.pwd != "" {
		t.Fatalf("ordinary SetPassword was called (%q)", fx.backend.pwd)
	}
}

// TestAPIDatabaseRootPasswordConfirm: the destructive confirm is the engine's
// own superuser name, checked before a connection is opened.
func TestAPIDatabaseRootPasswordConfirm(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EnginePostgreSQL, databaserepo.ManagementManaged)
	rec := apiWriteJSON(t, fx.s, fx.path("/root-password"), agentapi.DatabaseRootPasswordChange{
		Password: "n3w-Root-Pass!",
		Confirm:  "root",
	})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
	if fx.backend.rootPwd != "" {
		t.Fatalf("backend called before confirm: %q", fx.backend.rootPwd)
	}
}

// TestAPIDatabaseRootPasswordReadonly refuses the write on a readonly row even
// though the route is its own shape.
func TestAPIDatabaseRootPasswordReadonly(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementReadonly)
	rec := apiWriteJSON(t, fx.s, fx.path("/root-password"), agentapi.DatabaseRootPasswordChange{
		Password: "n3w-Root-Pass!",
		Confirm:  "root",
	})
	wantAPIError(t, rec, http.StatusForbidden, codeDatabaseReadOnly)
}

// TestAPIDatabaseRootPasswordMethod pins the one method the path serves.
func TestAPIDatabaseRootPasswordMethod(t *testing.T) {
	fx := newDatabaseUserFixture(t, databaserepo.EngineMariaDB, databaserepo.ManagementManaged)
	rec := apiDo(t, fx.s, http.MethodGet, fx.path("/root-password"),
		apiTestToken, "req_root_0001")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
}

// TestRewriteDatabaseDSNPasswordKeepsShape covers the two credential stores a
// root reset must keep usable: the MySQL driver form and a keyword PostgreSQL
// DSN with another parameter that must survive.
func TestRewriteDatabaseDSNPasswordKeepsShape(t *testing.T) {
	got, err := rewriteDatabaseDSNPassword(databaserepo.EngineMariaDB,
		"root:old@unix(/run/saopanel/mariadb/mysqld.sock)/app?parseTime=true", "root", "n3w!")
	if err != nil {
		t.Fatalf("rewrite mariadb: %v", err)
	}
	if !strings.Contains(got, "root:n3w!@unix(/run/saopanel/mariadb/mysqld.sock)/app") {
		t.Fatalf("mariadb DSN = %q", got)
	}

	got, err = rewritePostgresDSNPassword(
		"host=/run/saopanel/postgresql user=postgres dbname=postgres sslmode=disable", "postgres", "n3w pass")
	if err != nil {
		t.Fatalf("rewrite postgres: %v", err)
	}
	for _, want := range []string{"host=/run/saopanel/postgresql", "user=postgres",
		"dbname=postgres", "sslmode=disable", "password='n3w pass'"} {
		if !strings.Contains(got, want) {
			t.Fatalf("postgres DSN = %q, missing %q", got, want)
		}
	}
}

// TestRewritePostgresDSNURL: a URL DSN keeps its parameters and gets the new
// password on the user info.
func TestRewritePostgresDSNURL(t *testing.T) {
	got, err := rewritePostgresDSNPassword(
		"postgres://postgres:old@127.0.0.1:5432/app?sslmode=disable", "postgres", "n3w")
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if !strings.Contains(got, "n3w@127.0.0.1:5432/app") || !strings.Contains(got, "sslmode=disable") {
		t.Fatalf("url DSN = %q", got)
	}
}

// TestDatabaseDSNUserNeverReadsPassword: the helper reports the account only.
func TestDatabaseDSNUserNeverReadsPassword(t *testing.T) {
	if got := databaseDSNUser(databaserepo.EngineMariaDB, "root:secret@tcp(127.0.0.1:3306)/app"); got != "root" {
		t.Fatalf("user = %q", got)
	}
	if got := databaseDSNUser(databaserepo.EnginePostgreSQL,
		"postgres://admin:secret@127.0.0.1:5432/app"); got != "admin" {
		t.Fatalf("user = %q", got)
	}
}

// TestRewriteMariaDBURLKeepsQuery: the URL form carries TLS and timeout
// options; a root reset replaces only the password.
func TestRewriteMariaDBURLKeepsQuery(t *testing.T) {
	got, err := rewriteDatabaseDSNPassword(databaserepo.EngineMariaDB,
		"mysql://root:old@127.0.0.1:3306/app?tls=false&timeout=5s", "root", "n3w")
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if !strings.Contains(got, "root:n3w@127.0.0.1:3306/app") ||
		!strings.Contains(got, "tls=false") || !strings.Contains(got, "timeout=5s") {
		t.Fatalf("url DSN = %q", got)
	}
}
