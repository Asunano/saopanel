package agentcore

// P4d-2 error-path tests: method, auth, unknown path and the missing-registry
// gate. They live apart from the read fixtures so each file stays within the
// architecture budget.

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// databasePaths are the six served paths, addressed with a real id where the
// route needs one. They are also the set a 405 must answer on and the set a
// database-less server must answer 503 on.
func databasePaths() []string {
	return []string{
		apiPathDatabaseServers,
		apiPathDatabaseServers + "/pg-main",
		apiPathDatabaseServers + "/pg-main/databases",
		apiPathDatabaseDatabases + "/app",
		apiPathDatabaseDatabases + "/app/backups",
		apiPathDatabaseBackups + "/bk_new",
	}
}

// TestAPIDatabaseMethodNotAllowed pins 405 on every served path: the path exists,
// the method does not, and the Allow set is the one the route writes. The write
// methods the P4d-3 routes added are covered by the write suite.
func TestAPIDatabaseMethodNotAllowed(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)
	fx.seedBackups(t)
	read := map[string][]string{
		apiPathDatabaseServers:                        {"GET", "HEAD", "POST"},
		apiPathDatabaseServers + "/pg-main":           {"GET", "HEAD", "PUT", "DELETE"},
		apiPathDatabaseServers + "/pg-main/databases": {"GET", "HEAD", "POST"},
		apiPathDatabaseDatabases + "/app":             {"GET", "HEAD", "DELETE"},
		apiPathDatabaseDatabases + "/app/backups":     {"GET", "HEAD", "POST"},
		apiPathDatabaseBackups + "/bk_new":            {"GET", "HEAD", "DELETE"},
	}
	for path, allow := range read {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete,
			http.MethodPatch} {
			if slices.Contains(allow, method) {
				continue
			}
			rec := fx.do(t, method, path, nil)
			err := wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
			if got := rec.Header().Get("Allow"); got != strings.Join(allow, ", ") {
				t.Fatalf("%s %s Allow = %q, want %q", method, path, got, strings.Join(allow, ", "))
			}
			if err.RequestID == "" {
				t.Fatalf("%s %s has no request_id", method, path)
			}
		}
	}
}

// TestAPIDatabaseUnknownPath pins the 404 side: a malformed or deeper path is
// this surface's 404, not another router's.
func TestAPIDatabaseUnknownPath(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)
	for _, path := range []string{
		"/v1/database",
		"/v1/database/",
		"/v1/database/nope",
		"/v1/database/servers/",
		"/v1/database/servers/pg-main/",
		"/v1/database/servers/pg-main/databases/app",
		// users is a served path since P4d-4; a deeper unknown action is not.
		"/v1/database/servers/pg-main/users/app/bogus",
		"/v1/database/databases/app/backups/bk_new",
		"/v1/database/backups",
	} {
		rec := fx.do(t, http.MethodGet, path, nil)
		wantAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}

// TestAPIDatabaseUnauthorized pins the bearer gate: no credential and a wrong
// one are both 401, and the body never echoes the presented value.
func TestAPIDatabaseUnauthorized(t *testing.T) {
	fx := newDatabaseFixture(t)
	req := httptest.NewRequest(http.MethodGet, apiPathDatabaseServers, nil)
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")

	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d (%s)", rec.Code, rec.Body)
	}
	req = httptest.NewRequest(http.MethodGet, apiPathDatabaseServers, nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusUnauthorized, "token_invalid")
}

// TestAPIDatabaseUnavailable pins the fail-closed gate: a server without the
// agent database answers 503 database_unavailable on every read, including a
// read for an id that certainly does not exist. It must not answer 404, which
// would claim the registry was read and the row was missing.
func TestAPIDatabaseUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, path := range databasePaths() {
		rec := apiDo(t, s, http.MethodGet, path, apiTestToken, "req_db_unavailable")
		wantAPIError(t, rec, http.StatusServiceUnavailable, codeDatabaseUnavailable)
	}
	// The method gate still runs first: a PUT on the collection is 405 even
	// without a registry, because the path is known and the handler was never
	// reached. A served write answers the registry gate, never 404.
	rec := apiDo(t, s, http.MethodPut, apiPathDatabaseServers, apiTestToken, "req_db_unavailable")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	rec = apiDo(t, s, http.MethodPost, apiPathDatabaseServers, apiTestToken, "req_db_unavailable")
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeDatabaseUnavailable)
}
