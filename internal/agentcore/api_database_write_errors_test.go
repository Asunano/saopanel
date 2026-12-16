package agentcore

// P4d-3 error-path tests: authentication, the approval gate, the missing
// registry/verifier answers, the method matrix on the new write routes and the
// capabilities/tool-risk document.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

// databaseWriteMethods is the method set each served path accepts, in the Allow
// order the route writes.
func databaseWriteMethods() map[string][]string {
	return map[string][]string{
		apiPathDatabaseServers:                        {"GET", "HEAD", "POST"},
		apiPathDatabaseServers + "/pg-main":           {"GET", "HEAD", "PUT", "DELETE"},
		apiPathDatabaseServers + "/pg-main/databases": {"GET", "HEAD", "POST"},
		apiPathDatabaseDatabases + "/app":             {"GET", "HEAD", "DELETE"},
		apiPathDatabaseDatabases + "/app/backups":     {"GET", "HEAD", "POST"},
		apiPathDatabaseBackups + "/bk_01":             {"GET", "HEAD", "DELETE"},
	}
}

// TestAPIDatabaseWriteMethodNotAllowed pins 405 on the write routes and the Allow
// set of every served path: the path exists, the method does not.
func TestAPIDatabaseWriteMethodNotAllowed(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	for path, allow := range databaseWriteMethods() {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete,
			http.MethodPatch} {
			if slices.Contains(allow, method) {
				continue
			}
			rec := fx.do(t, method, path, nil, "")
			wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
			if got := rec.Header().Get("Allow"); got != joinAllow(allow) {
				t.Fatalf("%s %s Allow = %q, want %q", method, path, got, joinAllow(allow))
			}
		}
	}
}

func joinAllow(methods []string) string {
	out := ""
	for i, m := range methods {
		if i > 0 {
			out += ", "
		}
		out += m
	}
	return out
}

// TestAPIDatabaseWriteUnauthorized pins the bearer gate on a write: no
// credential and a wrong one are both 401.
func TestAPIDatabaseWriteUnauthorized(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	body := jsonBytes(t, databaseServerBody("pg-main"))
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathDatabaseServers, "", body, nil)
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
	rec = apiWriteBody(t, fx.s, http.MethodPost, apiPathDatabaseServers, "wrong", body, nil)
	wantAPIError(t, rec, http.StatusUnauthorized, "token_invalid")
}

// TestAPIDatabaseWriteApprovalRequired pins the §4.5 gate: a valid bearer token
// without an approval token is 403 approval_required, and the row is untouched.
func TestAPIDatabaseWriteApprovalRequired(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathDatabaseServers, apiTestToken,
		jsonBytes(t, databaseServerBody("pg-main")), nil)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)
	if rec = fx.do(t, http.MethodGet, apiPathDatabaseServers, nil, ""); rec.Code != http.StatusOK ||
		len(dataAs[agentapi.DatabaseServerList](t, envelopeOf(t, rec)).Items) != 0 {
		t.Fatalf("an unapproved POST created a row: %s", rec.Body)
	}
}

// TestAPIDatabaseWriteUnavailable pins the two fail-closed answers: a node
// without the agent database cannot serve the registry at all, and a node whose
// approval verifier is missing answers approval_unavailable instead of writing.
func TestAPIDatabaseWriteUnavailable(t *testing.T) {
	body := jsonBytes(t, databaseServerBody("pg-main"))

	noRegistry, _ := newTestAPIServer(t, APIOptions{})
	rec := apiWriteBody(t, noRegistry, http.MethodPost, apiPathDatabaseServers, apiTestToken, body, nil)
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeDatabaseUnavailable)

	// The registry gate runs before the approval gate: a method the path does
	// not serve is still 405, and a served write is 503 even unapproved.
	rec = apiDo(t, noRegistry, http.MethodPut, apiPathDatabaseServers, apiTestToken, "req_db_write")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")

	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	noVerifier, _ := newTestAPIServer(t, APIOptions{DB: db})
	// newTestAPIServer disables the gate; rebuild it with the gate on and no key.
	noVerifier.approval = nil
	rec = apiWriteBody(t, noVerifier, http.MethodPost, apiPathDatabaseServers, apiTestToken, body, nil)
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeApprovalUnavailable)
}

// TestAPIDatabaseWriteCapability pins the §8.1 document: the database domain now
// writes, every write is approval-gated, and the feature list names the new
// routes. long_tasks stays off because queueing a dump answers 201, not a job.
func TestAPIDatabaseWriteCapability(t *testing.T) {
	dom := databaseDomainCapability()
	if !dom.Read || !dom.Write || dom.LongTasks || dom.Approval != agentapi.ApprovalRequiredForWrite {
		t.Fatalf("database domain = %+v", dom)
	}
	if dom.Streaming == nil || len(dom.Streaming) != 0 {
		t.Fatalf("streaming = %v, want []", dom.Streaming)
	}
	for _, want := range []string{"servers", "server", "databases", "database", "backups",
		"backup", "create", "update", "delete", "backup.create", "backup.delete"} {
		if !slices.Contains(dom.Features, want) {
			t.Fatalf("feature %q missing from %v", want, dom.Features)
		}
	}

	// The tool ids are the wire contract; the risk class decides whether the
	// verifier demands the destructive confirm.
	risks := map[string]string{
		apiToolDatabaseWrite:        apiApprovalRiskWrite,
		apiToolDatabaseDelete:       apiApprovalRiskDestructive,
		apiToolDatabaseBackup:       apiApprovalRiskWrite,
		apiToolDatabaseBackupDelete: apiApprovalRiskDestructive,
	}
	for tool, want := range risks {
		if got := toolRisk(tool); got != want {
			t.Fatalf("toolRisk(%q) = %q, want %q", tool, got, want)
		}
	}
	if _, ok := writeToolMethod[apiToolDatabaseWrite]; ok {
		t.Fatal("database.write must stay out of writeToolMethod: it serves POST and PUT")
	}
}

// TestAPIDatabaseWriteBodyTooLarge pins the shared 64 KiB body bound: the
// approval gate answers 413 before the handler allocates the body.
func TestAPIDatabaseWriteBodyTooLarge(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	// A well-formed object that is one byte past the bound: invalid JSON would
	// fail the decoder's syntax check before the limit is reached.
	body := append([]byte(`{"name":"`), bytes.Repeat([]byte("x"), fileJSONBodyMaxBytes)...)
	body = append(body, '"', '}')
	req := httptest.NewRequest(http.MethodPost, apiPathDatabaseServers, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set(apiApprovalHeader, fx.approve(t, apiToolDatabaseWrite, http.MethodPost,
		apiPathDatabaseServers, body))
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
}
