package agentcore

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/panelkey"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

func TestApprovalWriteAcceptedAndConsumed(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "approved.txt")
	targetURL := contentURL(target)
	token := fx.mint(t, apiToolFilesWrite, http.MethodPut, targetURL, []byte("one"), nil)

	if rec := fx.do(t, http.MethodPut, targetURL, []byte("one"), token); rec.Code != http.StatusOK {
		t.Fatalf("approved write: status = %d (%s)", rec.Code, rec.Body)
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "one" {
		t.Fatalf("file content = %q, %v", body, err)
	}

	row := fx.lastConsumed(t)
	if row.tool != apiToolFilesWrite || row.node != approvalTestNode || row.client != apiClientIDLocal {
		t.Fatalf("consumed row = %+v", row)
	}
	if row.argsHash != approvaltoken.ArgsHash(http.MethodPut, targetURL, []byte("one")) {
		t.Fatalf("args_hash = %q, want the request's hash", row.argsHash)
	}
	if row.jti == "" || row.approvalID != "ap_"+row.jti[:8] {
		t.Fatalf("consumed row lost the token id: %+v", row)
	}
	// consumed_at and exp are unix milliseconds (§4.6.1), exp past the token's
	// own deadline by the clock skew.
	if row.consumedAt != apiTestNow.UnixMilli() {
		t.Fatalf("consumed_at = %d, want %d", row.consumedAt, apiTestNow.UnixMilli())
	}
	wantExp := apiTestNow.Add(5*time.Minute + approvaltoken.Skew).UnixMilli()
	if row.exp != wantExp {
		t.Fatalf("exp = %d, want %d", row.exp, wantExp)
	}

	// The same token, on the same bytes, is spent: replay is a conflict, not a
	// second write.
	rec := fx.do(t, http.MethodPut, targetURL, []byte("one"), token)
	wantAPIError(t, rec, http.StatusConflict, codeApprovalReplayed)
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("replay left %d consumed rows, want 1", n)
	}

	// A fresh jti authorises a fresh request: one token is one request, not one
	// tool per node.
	second := filepath.Join(fx.root, "www", "approved2.txt")
	secondURL := contentURL(second)
	secondToken := fx.mint(t, apiToolFilesWrite, http.MethodPut, secondURL, []byte("two"), nil)
	if rec := fx.do(t, http.MethodPut, secondURL, []byte("two"), secondToken); rec.Code != http.StatusOK {
		t.Fatalf("second approved write: status = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want 2", n)
	}
}

func TestApprovalRejectsTokenBinding(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "rejected.txt")
	targetURL := contentURL(target)
	body := []byte("payload")
	otherHash := approvaltoken.ArgsHash(http.MethodPut, targetURL, []byte("other"))
	expiredAt := apiTestNow.Add(-time.Minute).Unix()

	cases := []struct {
		name   string
		sign   *panelkey.Key
		mutate func(*approvaltoken.Claims)
		code   string
	}{
		{"wrong node", nil, func(c *approvaltoken.Claims) { c.NodeID = "n_other" }, codeApprovalNodeMismatch},
		{"wrong audience", nil, func(c *approvaltoken.Claims) { c.Audience = approvalAudience("n_other") }, codeApprovalNodeMismatch},
		{"wrong client", nil, func(c *approvaltoken.Claims) { c.ClientID = "panel-main" }, codeApprovalClientMismatch},
		{"wrong tool", nil, func(c *approvaltoken.Claims) { c.Tool = apiToolFilesMkdir }, codeApprovalToolMismatch},
		// A destructive token is not a write token: the signature is fine, the
		// risk class is the one thing the route declares and the token cannot
		// override.
		{"wrong risk", nil, func(c *approvaltoken.Claims) { c.Risk = "destructive" }, codeApprovalRiskMismatch},
		{"wrong args", nil, func(c *approvaltoken.Claims) { c.ArgsHash = otherHash }, codeApprovalArgsMismatch},
		{"expired", nil, func(c *approvaltoken.Claims) { c.ExpiresAt = expiredAt }, codeApprovalExpired},
		{"foreign signature", fx.other, nil, codeApprovalInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			signer := fx.key
			if tc.sign != nil {
				signer = tc.sign
			}
			token := fx.mintWith(t, signer, apiToolFilesWrite, http.MethodPut, targetURL, body, tc.mutate)
			rec := fx.do(t, http.MethodPut, targetURL, body, token)
			wantAPIError(t, rec, http.StatusForbidden, tc.code)
			if n := fx.consumedCount(t); n != 0 {
				t.Fatalf("a rejected token was consumed (%d rows)", n)
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatal("a rejected token wrote the file")
			}
		})
	}

	rec := fx.do(t, http.MethodPut, targetURL, body, "not-a-compact-jwt")
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalInvalid)
}

func TestApprovalMissingTokenAndReadsStayOpen(t *testing.T) {
	fx := newApprovalFixture(t)
	www := filepath.Join(fx.root, "www")
	target := filepath.Join(www, "no-token.txt")
	wantAPIError(t, fx.do(t, http.MethodPut, contentURL(target), []byte("x"), ""),
		http.StatusForbidden, codeApprovalRequired)
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("a write without an approval token created the file")
	}

	// §4.7: reads need no approval, and the trash list is a read.
	reads := []string{
		apiPathFiles + "?path=" + url.QueryEscape(www),
		contentURL(filepath.Join(www, "index.html")),
		apiPathFilesStat + "?path=" + url.QueryEscape(filepath.Join(www, "index.html")),
		apiPathFilesTrash,
	}
	for _, target := range reads {
		if rec := fx.do(t, http.MethodGet, target, nil, ""); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d (%s)", target, rec.Code, rec.Body)
		}
	}
}

// TestApprovalEveryWriteRoute pins the route -> tool mapping: the named tool is
// accepted, a neighbouring tool is not. It covers every write route of P2b-3,
// which is the only way a new route cannot quietly skip the gate.
func TestApprovalEveryWriteRoute(t *testing.T) {
	fx := newApprovalFixture(t)
	www := filepath.Join(fx.root, "www")
	routes := []struct {
		name, method, target, tool string
		body                       []byte
		code                       string // code after the gate passed; "" is 200
	}{
		{"content", http.MethodPut, contentURL(filepath.Join(www, "route.txt")),
			apiToolFilesWrite, []byte("route"), ""},
		{"mkdir", http.MethodPost, apiPathFilesDirectories, apiToolFilesMkdir,
			jsonBytes(t, agentapi.FileMkdirRequest{Path: filepath.Join(www, "route-dir")}), ""},
		{"rename", http.MethodPost, apiPathFilesRename, apiToolFilesRename,
			jsonBytes(t, agentapi.FilePathPair{Path: filepath.Join(www, "rename-src.txt"), Dest: filepath.Join(www, "rename-dst.txt")}), ""},
		{"copy", http.MethodPost, apiPathFilesCopy, apiToolFilesCopy,
			jsonBytes(t, agentapi.FilePathPair{Path: filepath.Join(www, "copy-src.txt"), Dest: filepath.Join(www, "copy-dst.txt")}), ""},
		{"chmod", http.MethodPost, apiPathFilesChmod, apiToolFilesChmod,
			jsonBytes(t, agentapi.FileChmodRequest{Path: filepath.Join(www, "index.html"), Mode: "0640"}), ""},
		{"delete", http.MethodDelete, deleteURL(filepath.Join(www, "delete-me.txt"), "delete-me.txt"),
			apiToolFilesDelete, nil, ""},
		{"trash restore", http.MethodPost, apiPathFilesTrashRestore, apiToolFilesTrashRestore,
			jsonBytes(t, agentapi.FileTrashRestoreRequest{ID: "tr_absent"}), "trash_not_found"},
		{"trash purge", http.MethodPost, apiPathFilesTrashPurge, apiToolFilesTrashPurge,
			jsonBytes(t, agentapi.FileTrashPurgeRequest{ID: "tr_absent"}), "trash_not_found"},
	}
	for _, tc := range routes {
		t.Run(tc.name, func(t *testing.T) {
			token := fx.mint(t, tc.tool, tc.method, tc.target, tc.body, nil)
			rec := fx.do(t, tc.method, tc.target, tc.body, token)
			if tc.code != "" {
				wantAPIError(t, rec, http.StatusNotFound, tc.code)
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
		})
		t.Run(tc.name+"/wrong tool", func(t *testing.T) {
			token := fx.mint(t, "files.not_this_one", tc.method, tc.target, tc.body, nil)
			wantAPIError(t, fx.do(t, tc.method, tc.target, tc.body, token),
				http.StatusForbidden, codeApprovalToolMismatch)
		})
	}
}

// TestApprovalUnavailable pins fail-closed: without a DB or without the panel
// key the write endpoints are 503, never "approval not required".
func TestApprovalUnavailable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	key, err := panelkey.LoadOrCreate(root)
	if err != nil {
		t.Fatalf("panel key: %v", err)
	}
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	defer db.Close()

	cases := []struct {
		name       string
		db         *store.DB
		pubKeyFile string
	}{
		{"no db", nil, key.PublicPath},
		{"no key", db, filepath.Join(root, "etc", "agent", "absent.pub")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := &apiTestClock{at: apiTestNow}
			a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: approvalTestNode}
			s, err := NewAPIServer(a, APIOptions{
				TokenFile: writeTokenFile(t, apiTestToken, 0o600), Now: clock.Now,
				Logger: discardLogger(), DB: tc.db, PanelPubKeyFile: tc.pubKeyFile,
			})
			if err != nil {
				t.Fatalf("NewAPIServer: %v", err)
			}
			target := contentURL(filepath.Join(root, "www", "unavailable.txt"))
			rec := apiWriteBody(t, s, http.MethodPut, target, apiTestToken, []byte("x"), nil)
			wantAPIError(t, rec, http.StatusServiceUnavailable, codeApprovalUnavailable)
		})
	}
}

// TestApprovalKeyPublishedAfterStart is the Docker-smoke order: the agent is up
// while the panel has written no key yet. The same server must start accepting
// writes once the file appears — a missing key is a retry, not a startup
// verdict — and a malformed key must be just as recoverable.
func TestApprovalKeyPublishedAfterStart(t *testing.T) {
	fx := newApprovalFixtureLazy(t, true)
	target := contentURL(filepath.Join(fx.root, "www", "late.txt"))
	body := []byte("late")
	token := func() string { return fx.mint(t, apiToolFilesWrite, http.MethodPut, target, body, nil) }

	wantAPIError(t, fx.do(t, http.MethodPut, target, body, token()),
		http.StatusServiceUnavailable, codeApprovalUnavailable)
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("a token was consumed without a key (%d rows)", n)
	}

	// A key that is there but unreadable is a 503 too, and still retried.
	fx.publishRaw(t, "not-base64-and-not-a-key")
	wantAPIError(t, fx.do(t, http.MethodPut, target, body, token()),
		http.StatusServiceUnavailable, codeApprovalUnavailable)

	// The panel publishes the real key; no restart, no new server.
	fx.publish(t)
	rec := fx.do(t, http.MethodPut, target, body, token())
	if rec.Code != http.StatusOK {
		t.Fatalf("write after the key appeared: status = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want 1", n)
	}
}

// TestApprovalDisabledGateIsInert pins the test-only escape hatch as inert
// rather than nil: nil is 503, and the file fixtures would silently stop
// proving anything about routing.
func TestApprovalDisabledGateIsInert(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	if s.approval == nil || !s.approval.disabled {
		t.Fatalf("DisableApproval must leave an inert gate, got %+v", s.approval)
	}
}

// TestApprovalBodyTooLarge bounds the hash: a body the agent cannot hash is
// rejected before anything is consumed or written.
func TestApprovalBodyTooLarge(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "big.txt")
	targetURL := contentURL(target)
	body := bytes.Repeat([]byte("a"), apiApprovalBodyLimit+1)
	token := fx.mint(t, apiToolFilesWrite, http.MethodPut, targetURL, body, nil)

	rec := fx.do(t, http.MethodPut, targetURL, body, token)
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("an oversized request created the file")
	}
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("an oversized request consumed %d tokens", n)
	}
}

// destructiveCall drives approvalVerifier.Require the way a site route will: no
// site write endpoint is wired in P3b-1/2, so the test calls the gate directly
// with the tool a route would pass. It mints a token for exactly this request.
func destructiveCall(t *testing.T, fx *approvalFixture, tool, method, target string,
	body []byte, risk string) (bool, *httptest.ResponseRecorder) {
	t.Helper()
	token := fx.mint(t, tool, method, target, body, func(c *approvaltoken.Claims) { c.Risk = risk })
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Header.Set(apiApprovalHeader, token)
	rec := httptest.NewRecorder()
	return fx.s.approval.Require(rec, req, tool), rec
}

// TestApprovalDestructiveConfirm is §4.7 at the verifier: a destructive tool
// needs the destructive risk class and a confirm field equal to the route's
// target id, and a failure leaves the one-shot token unspent.
func TestApprovalDestructiveConfirm(t *testing.T) {
	confirm := func(id string) []byte { return []byte(`{"confirm":"` + id + `"}`) }
	cases := []struct {
		name    string
		tool    string
		method  string
		target  string
		body    []byte
		risk    string
		allowed bool
		status  int
		code    string
		reason  string
	}{
		{"site delete confirmed", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog",
			confirm("blog"), apiApprovalRiskDestructive, true, 0, "", ""},
		{"trash purge confirmed", apiToolSitesDelete, http.MethodDelete, apiPathSitesTrash + "/tr_9",
			confirm("tr_9"), apiApprovalRiskDestructive, true, 0, "", ""},
		{"write token on destructive route", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog",
			confirm("blog"), apiApprovalRiskWrite, false, http.StatusForbidden, codeApprovalRiskMismatch, ""},
		{"destructive token on write route", apiToolSitesUpdate, http.MethodPut, apiPathSites + "/blog",
			confirm("blog"), apiApprovalRiskDestructive, false, http.StatusForbidden, codeApprovalRiskMismatch, ""},
		{"confirm missing", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog",
			nil, apiApprovalRiskDestructive, false, http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_required"},
		{"body without confirm", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog",
			[]byte(`{"expected_version":7}`), apiApprovalRiskDestructive, false,
			http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_required"},
		{"confirm mismatch", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog",
			confirm("shop"), apiApprovalRiskDestructive, false,
			http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_mismatch"},
		{"underivable target", apiToolSitesDelete, http.MethodDelete, apiPathSites + "/blog/certificates",
			confirm("blog"), apiApprovalRiskDestructive, false,
			http.StatusUnprocessableEntity, codeArgsInvalid, "confirm_required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newApprovalFixture(t)
			allowed, rec := destructiveCall(t, fx, tc.tool, tc.method, tc.target, tc.body, tc.risk)
			if allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (%d %s)", allowed, tc.allowed, rec.Code, rec.Body)
			}
			if tc.allowed {
				if n := fx.consumedCount(t); n != 1 {
					t.Fatalf("consumed rows = %d, want 1", n)
				}
				if row := fx.lastConsumed(t); row.tool != tc.tool {
					t.Fatalf("consumed tool = %q, want %q", row.tool, tc.tool)
				}
				return
			}
			err := wantAPIError(t, rec, tc.status, tc.code)
			if tc.reason != "" && err.Details["reason"] != tc.reason {
				t.Fatalf("reason = %v, want %q", err.Details["reason"], tc.reason)
			}
			if n := fx.consumedCount(t); n != 0 {
				t.Fatalf("a rejected destructive call consumed %d tokens", n)
			}
		})
	}
}

// TestApprovalConfirmIsBoundToBytes pins that confirm participates in args_hash:
// the same token with a different confirm is a different request.
func TestApprovalConfirmIsBoundToBytes(t *testing.T) {
	fx := newApprovalFixture(t)
	target := apiPathSites + "/blog"
	token := fx.mint(t, apiToolSitesDelete, http.MethodDelete, target,
		[]byte(`{"confirm":"blog"}`), func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	req := httptest.NewRequest(http.MethodDelete, target, bytes.NewReader([]byte(`{"confirm":"shop"}`)))
	req.Header.Set(apiApprovalHeader, token)
	rec := httptest.NewRecorder()
	if fx.s.approval.Require(rec, req, apiToolSitesDelete) {
		t.Fatal("a token minted for another confirm was accepted")
	}
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalArgsMismatch)
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("a mismatched body consumed %d tokens", n)
	}
}
