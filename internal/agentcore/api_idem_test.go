package agentcore

// P2b-2 tests: the idempotency table is exercised through real HTTP requests
// and a real node database. The approval fixture is used where the point is
// that a replay must not spend the token; the plain fixture disables approval
// because those cases are about the table itself.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

// idemFixture is a rooted file fixture with a real agent DB and the approval
// gate disabled: begin/finish are what these tests observe.
type idemFixture struct {
	root  string
	s     *APIServer
	db    *store.DB
	clock *apiTestClock
}

func newIdemFixture(t *testing.T) *idemFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	writeFixture(t, filepath.Join(root, "www", "index.html"), "<h1>hi</h1>", 0o644)
	writeFixture(t, filepath.Join(root, "www", "delete-me.txt"), "bye", 0o644)
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		Now:             clock.Now,
		Logger:          discardLogger(),
		DB:              db,
		DisableApproval: true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return &idemFixture{root: root, s: s, db: db, clock: clock}
}

// do sends one write with an optional Idempotency-Key and extra headers.
func (fx *idemFixture) do(t *testing.T, method, target string, body []byte,
	key string, extra map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	headers := make(map[string]string, len(extra)+1)
	for k, v := range extra {
		headers[k] = v
	}
	if key != "" {
		headers[apiIdemHeader] = key
	}
	return apiWriteBody(t, fx.s, method, target, apiTestToken, body, headers)
}

func (fx *idemFixture) count(t *testing.T) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(1) FROM idempotency_keys`).Scan(&n); err != nil {
		t.Fatalf("count idempotency_keys: %v", err)
	}
	return n
}

// idemRowShape is the stored response of one key.
type idemRowShape struct {
	status    int
	body      string
	bodySHA   string
	requestID string
}

func (fx *idemFixture) row(t *testing.T, key string) idemRowShape {
	t.Helper()
	var out idemRowShape
	err := fx.db.SQL().QueryRow(`SELECT status_code, COALESCE(response_body, ''),
		body_sha256, request_id FROM idempotency_keys WHERE idempotency_key = ?`, key).
		Scan(&out.status, &out.body, &out.bodySHA, &out.requestID)
	if err != nil {
		t.Fatalf("read idempotency row %q: %v", key, err)
	}
	return out
}

func TestIdempotentWriteStoresAndReplays(t *testing.T) {
	fx := newIdemFixture(t)
	target := filepath.Join(fx.root, "www", "idem.txt")
	targetURL := contentURL(target)
	key, body := "idem-write-1", []byte("one")

	first := fx.do(t, http.MethodPut, targetURL, body, key,
		map[string]string{"If-None-Match": "*"})
	if first.Code != http.StatusOK {
		t.Fatalf("first write: status = %d (%s)", first.Code, first.Body)
	}
	if got := first.Header().Get(apiIdemReplayedHeader); got != "" {
		t.Fatalf("first write already marked replayed: %q", got)
	}
	row := fx.row(t, key)
	if row.status != http.StatusOK || row.body != first.Body.String() {
		t.Fatalf("stored row = %+v, first body = %q", row, first.Body)
	}
	if row.bodySHA != idemBodyHash(body) {
		t.Fatalf("body_sha256 = %q, want %q", row.bodySHA, idemBodyHash(body))
	}
	if row.requestID != first.Header().Get("X-Request-Id") {
		t.Fatalf("request_id = %q, header = %q", row.requestID,
			first.Header().Get("X-Request-Id"))
	}

	// The replay carries the same bytes even though it has no If-None-Match
	// and no approval token: the handler is not reached.
	second := fx.do(t, http.MethodPut, targetURL, body, key, nil)
	if second.Code != http.StatusOK {
		t.Fatalf("replay: status = %d (%s)", second.Code, second.Body)
	}
	if got := second.Header().Get(apiIdemReplayedHeader); got != "true" {
		t.Fatalf("replay header = %q", got)
	}
	if second.Body.String() != first.Body.String() {
		t.Fatalf("replay body = %q, want %q", second.Body, first.Body)
	}
	if n := fx.count(t); n != 1 {
		t.Fatalf("rows after replay = %d, want 1", n)
	}
	if content, err := readFile(target); err != nil || content != "one" {
		t.Fatalf("file content = %q, %v", content, err)
	}
}

func readFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	return string(raw), err
}

func TestIdempotentSameKeyDifferentBodyConflicts(t *testing.T) {
	fx := newIdemFixture(t)
	target := filepath.Join(fx.root, "www", "idem-conflict.txt")
	targetURL := contentURL(target)
	key := "idem-conflict-1"

	first := fx.do(t, http.MethodPut, targetURL, []byte("one"), key,
		map[string]string{"If-None-Match": "*"})
	if first.Code != http.StatusOK {
		t.Fatalf("first write: status = %d (%s)", first.Code, first.Body)
	}
	rec := fx.do(t, http.MethodPut, targetURL, []byte("two"), key, nil)
	err := wantAPIError(t, rec, http.StatusConflict, codeIdemConflict)
	if got := err.Details["original_request_id"]; got != first.Header().Get("X-Request-Id") {
		t.Fatalf("original_request_id = %v, want %q", got,
			first.Header().Get("X-Request-Id"))
	}
	if n := fx.count(t); n != 1 {
		t.Fatalf("rows after conflict = %d, want 1", n)
	}
	if content, err := readFile(target); err != nil || content != "one" {
		t.Fatalf("file content = %q, %v", content, err)
	}
}

func TestIdempotentInProgressAndFailureRetry(t *testing.T) {
	fx := newIdemFixture(t)
	target := filepath.Join(fx.root, "www", "idem-busy.txt")
	targetURL := contentURL(target)
	body := []byte("busy")
	key := "idem-busy-1"
	now := fx.clock.Now()
	if _, err := fx.db.SQL().ExecContext(context.Background(), `INSERT INTO idempotency_keys
		(node_id, client_id, method, request_target, idempotency_key,
		 body_sha256, request_id, status_code, created_at, expires_at)
		VALUES ('n_test', 'local', 'PUT', ?, ?, ?, 'req_busy', 0, ?, ?)`,
		targetURL, key, idemBodyHash(body), now.UnixMilli(),
		now.Add(idemTTL).UnixMilli()); err != nil {
		t.Fatalf("insert placeholder: %v", err)
	}
	rec := fx.do(t, http.MethodPut, targetURL, body, key, nil)
	wantAPIError(t, rec, http.StatusConflict, codeIdemInProgress)
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("in-progress key executed the handler")
	}

	// A non-2xx response deletes the placeholder, so the same key may retry
	// once the precondition is corrected.
	retryTarget := filepath.Join(fx.root, "www", "idem-retry.txt")
	retryURL := contentURL(retryTarget)
	retryKey := "idem-retry-1"
	bad := fx.do(t, http.MethodPut, retryURL, []byte("retry"), retryKey,
		map[string]string{"If-Match": `"file:deadbeef"`})
	wantAPIError(t, bad, http.StatusConflict, "precondition_failed")
	if n := fx.count(t); n != 1 { // only the manual busy row
		t.Fatalf("rows after failed handler = %d, want 1", n)
	}
	good := fx.do(t, http.MethodPut, retryURL, []byte("retry"), retryKey,
		map[string]string{"If-None-Match": "*"})
	if good.Code != http.StatusOK {
		t.Fatalf("retry after failure: status = %d (%s)", good.Code, good.Body)
	}
	if row := fx.row(t, retryKey); row.status != http.StatusOK {
		t.Fatalf("retry row = %+v", row)
	}
}

func TestIdempotentNoKeyAndInvalidKeys(t *testing.T) {
	fx := newIdemFixture(t)
	base := filepath.Join(fx.root, "www")
	for _, name := range []string{"no-key.txt", "blank-key.txt", "long-key.txt", "bad-key.txt"} {
		rec := fx.do(t, http.MethodPut, contentURL(filepath.Join(base, name)),
			[]byte("x"), "", map[string]string{"If-None-Match": "*"})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d (%s)", name, rec.Code, rec.Body)
		}
	}
	if n := fx.count(t); n != 0 {
		t.Fatalf("keyless writes touched idempotency_keys: %d rows", n)
	}

	// Whitespace is the same as absent: the header is trimmed before use.
	rec := fx.do(t, http.MethodPut, contentURL(filepath.Join(base, "blank-key.txt")),
		[]byte("y"), "   ", map[string]string{"If-Match": `"file:` + fileSHA("x") + `"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("blank key: status = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.count(t); n != 0 {
		t.Fatalf("blank key touched idempotency_keys: %d rows", n)
	}

	for name, key := range map[string]string{
		"too long":     strings.Repeat("a", idemMaxKeyBytes+1),
		"bad alphabet": "bad key!",
	} {
		target := contentURL(filepath.Join(base, "invalid-"+name+".txt"))
		rec := fx.do(t, http.MethodPut, target, []byte("x"), key,
			map[string]string{"If-None-Match": "*"})
		envErr := wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
		if envErr.Details["field"] != apiIdemHeader {
			t.Fatalf("%s: field = %v", name, envErr.Details["field"])
		}
	}
	if n := fx.count(t); n != 0 {
		t.Fatalf("invalid keys touched idempotency_keys: %d rows", n)
	}

	// A 128-byte key is still valid and gets a row.
	rec = fx.do(t, http.MethodPut, contentURL(filepath.Join(base, "max-key.txt")),
		[]byte("x"), strings.Repeat("a", idemMaxKeyBytes),
		map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusOK {
		t.Fatalf("128-byte key: status = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.count(t); n != 1 {
		t.Fatalf("128-byte key rows = %d, want 1", n)
	}
}

func TestIdempotentReplaySkipsApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "idem-approved.txt")
	targetURL := contentURL(target)
	key, body := "idem-approval-1", []byte("approved")
	token := fx.mint(t, apiToolFilesWrite, http.MethodPut, targetURL, body, nil)
	headers := map[string]string{
		apiApprovalHeader: token,
		apiIdemHeader:     key,
	}

	first := apiWriteBody(t, fx.s, http.MethodPut, targetURL, apiTestToken, body, headers)
	if first.Code != http.StatusOK {
		t.Fatalf("first approved write: status = %d (%s)", first.Code, first.Body)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows after first write = %d, want 1", n)
	}

	// The very same approval token is still in the headers. A replay must
	// answer from the table, not return approval_replayed.
	second := apiWriteBody(t, fx.s, http.MethodPut, targetURL, apiTestToken, body, headers)
	if second.Code != http.StatusOK {
		t.Fatalf("replay: status = %d (%s)", second.Code, second.Body)
	}
	if got := second.Header().Get(apiIdemReplayedHeader); got != "true" {
		t.Fatalf("replay header = %q", got)
	}
	if second.Body.String() != first.Body.String() {
		t.Fatalf("replay body = %q, want %q", second.Body, first.Body)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("replay consumed the approval: %d rows", n)
	}

	// A conflicting body is also decided before approval, so the token stays
	// unspent.
	conflict := apiWriteBody(t, fx.s, http.MethodPut, targetURL, apiTestToken,
		[]byte("different"), headers)
	wantAPIError(t, conflict, http.StatusConflict, codeIdemConflict)
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("conflict consumed the approval: %d rows", n)
	}
}

func TestIdempotentCoversMkdirAndDelete(t *testing.T) {
	fx := newIdemFixture(t)
	dir := filepath.Join(fx.root, "www", "idem-dir")
	mkdirBody := jsonBytes(t, agentapi.FileMkdirRequest{Path: dir})
	first := fx.do(t, http.MethodPost, apiPathFilesDirectories, mkdirBody, "idem-mkdir-1", nil)
	if first.Code != http.StatusOK {
		t.Fatalf("mkdir: status = %d (%s)", first.Code, first.Body)
	}
	replay := fx.do(t, http.MethodPost, apiPathFilesDirectories, mkdirBody, "idem-mkdir-1", nil)
	if replay.Code != http.StatusOK || replay.Header().Get(apiIdemReplayedHeader) != "true" {
		t.Fatalf("mkdir replay = %d %q", replay.Code, replay.Header().Get(apiIdemReplayedHeader))
	}
	if replay.Body.String() != first.Body.String() {
		t.Fatalf("mkdir replay body = %q, want %q", replay.Body, first.Body)
	}

	victim := filepath.Join(fx.root, "www", "delete-me.txt")
	delURL := deleteURL(victim, "delete-me.txt")
	deleted := fx.do(t, http.MethodDelete, delURL, nil, "idem-delete-1", nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete: status = %d (%s)", deleted.Code, deleted.Body)
	}
	again := fx.do(t, http.MethodDelete, delURL, nil, "idem-delete-1", nil)
	if again.Code != http.StatusOK || again.Header().Get(apiIdemReplayedHeader) != "true" {
		t.Fatalf("delete replay = %d %q", again.Code, again.Header().Get(apiIdemReplayedHeader))
	}
	if again.Body.String() != deleted.Body.String() {
		t.Fatalf("delete replay body = %q, want %q", again.Body, deleted.Body)
	}
}

func TestIdempotentBodyTooLarge(t *testing.T) {
	fx := newIdemFixture(t)
	target := contentURL(filepath.Join(fx.root, "www", "idem-big.txt"))
	body := bytes.Repeat([]byte("a"), maxFileWriteBytes+1)
	rec := fx.do(t, http.MethodPut, target, body, "idem-big-1",
		map[string]string{"If-None-Match": "*"})
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
	if n := fx.count(t); n != 0 {
		t.Fatalf("oversized body inserted %d idempotency rows", n)
	}
}

func TestIdempotentUnavailableWithoutDB(t *testing.T) {
	fx := newFileFixture(t)
	target := contentURL(filepath.Join(fx.root, "www", "no-db.txt"))
	rec := apiWriteBody(t, fx.s, http.MethodPut, target, apiTestToken, []byte("x"),
		map[string]string{apiIdemHeader: "idem-no-db-1", "If-None-Match": "*"})
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeIdemUnavailable)
	if _, err := os.Stat(filepath.Join(fx.root, "www", "no-db.txt")); err == nil {
		t.Fatal("a key on a DB-less server still wrote the file")
	}
}
