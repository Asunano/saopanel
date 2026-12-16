package agentcore

// Approval test fixtures: a real agent DB for approval_consumed, a real panel
// key for signatures and the pinned test clock, so a test only has to say which
// tool it is approving. Kept out of api_approval_test.go to stay inside the
// file budget.

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/panelkey"
	"saopanel/internal/core/store"
	"saopanel/pkg/approvaltoken"
)

// approvalTestNode is the fixture node id; the claims bind to it.
const approvalTestNode = "n_test"

// approvalFixture is a rooted file fixture whose server enforces the approval
// gate. pubPath is the file the server watches for the panel key: normally the
// key is already there, in the late-key fixture it appears mid-test.
type approvalFixture struct {
	root    string
	s       *APIServer
	key     *panelkey.Key
	other   *panelkey.Key // a second panel key: a valid token somebody else signed
	db      *store.DB
	clock   *apiTestClock
	pubPath string
}

// newApprovalFixture is the normal order: the panel published its key before
// the agent started.
func newApprovalFixture(t *testing.T) *approvalFixture {
	t.Helper()
	return newApprovalFixtureLazy(t, false)
}

// newApprovalFixtureLazy builds the same server. With lateKey the key is
// generated elsewhere and the watched path stays empty, which is the Docker
// smoke order: the agent is up, the panel is initialised afterwards.
func newApprovalFixtureLazy(t *testing.T, lateKey bool) *approvalFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	www := filepath.Join(root, "www")
	writeFixture(t, filepath.Join(www, "index.html"), "<h1>hi</h1>", 0o644)
	writeFixture(t, filepath.Join(www, "rename-src.txt"), "src", 0o644)
	writeFixture(t, filepath.Join(www, "copy-src.txt"), "src", 0o644)
	writeFixture(t, filepath.Join(www, "delete-me.txt"), "bye", 0o644)

	keyRoot := root
	if lateKey {
		keyRoot = t.TempDir()
	}
	key, err := panelkey.LoadOrCreate(keyRoot)
	if err != nil {
		t.Fatalf("panel key: %v", err)
	}
	other, err := panelkey.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatalf("second panel key: %v", err)
	}
	pubPath := key.PublicPath
	if lateKey {
		pubPath = filepath.Join(root, "etc", "agent", "panel_ed25519.pub")
	}

	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: approvalTestNode, name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		Now:             clock.Now,
		Logger:          discardLogger(),
		DB:              db,
		PanelPubKeyFile: pubPath,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return &approvalFixture{root: root, s: s, key: key, other: other, db: db, clock: clock, pubPath: pubPath}
}

// publish writes this fixture's panel public key where the server watches for
// it, which is how a panel that started later becomes trusted.
func (fx *approvalFixture) publish(t *testing.T) {
	t.Helper()
	fx.publishRaw(t, base64.StdEncoding.EncodeToString(fx.key.PublicKey()))
}

// publishRaw writes arbitrary bytes at the key path: a malformed key must be as
// unavailable as a missing one.
func (fx *approvalFixture) publishRaw(t *testing.T, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(fx.pubPath), 0o755); err != nil {
		t.Fatalf("mkdir key dir: %v", err)
	}
	if err := os.WriteFile(fx.pubPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write panel pubkey: %v", err)
	}
}

// mint signs one approval token for exactly this request with the fixture key.
func (fx *approvalFixture) mint(t *testing.T, tool, method, target string, body []byte,
	mutate func(*approvaltoken.Claims)) string {
	t.Helper()
	return fx.mintWith(t, fx.key, tool, method, target, body, mutate)
}

// mintWith is mint with an explicit signing key; a claim set signed by the
// second key is a well-formed token that must not verify.
func (fx *approvalFixture) mintWith(t *testing.T, signing *panelkey.Key, tool, method, target string,
	body []byte, mutate func(*approvaltoken.Claims)) string {
	t.Helper()
	now := fx.clock.Now()
	jti, err := approvaltoken.RandomJTI()
	if err != nil {
		t.Fatalf("random jti: %v", err)
	}
	c := approvaltoken.Claims{
		Issuer: "panel", Audience: approvalAudience(approvalTestNode),
		ClientID: apiClientIDLocal, ApprovalID: "ap_" + jti[:8], Tool: tool,
		ArgsHash: approvaltoken.ArgsHash(method, target, body),
		NodeID:   approvalTestNode, Actor: "alice", Risk: apiApprovalRiskWrite,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(5 * time.Minute).Unix(), JTI: jti,
	}
	if mutate != nil {
		mutate(&c)
	}
	signed, err := signing.Sign(c)
	if err != nil {
		t.Fatalf("sign approval token: %v", err)
	}
	return signed
}

// do sends one authenticated request with an optional approval token.
func (fx *approvalFixture) do(t *testing.T, method, target string, body []byte, token string) *httptest.ResponseRecorder {
	t.Helper()
	headers := map[string]string{}
	if token != "" {
		headers[apiApprovalHeader] = token
	}
	return apiWriteBody(t, fx.s, method, target, apiTestToken, body, headers)
}

func (fx *approvalFixture) consumedCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(`SELECT COUNT(1) FROM approval_consumed`).Scan(&n); err != nil {
		t.Fatalf("count approval_consumed: %v", err)
	}
	return n
}

// consumedRow is the stored shape of one spent token: what the audit trail and
// the panel's reconciliation read.
type consumedRow struct {
	jti, approvalID, tool, argsHash, node, client string
	consumedAt, exp                               int64
}

func (fx *approvalFixture) lastConsumed(t *testing.T) consumedRow {
	t.Helper()
	var r consumedRow
	err := fx.db.SQL().QueryRow(`SELECT jti, approval_id, tool, args_hash, node_id, client_id,
		consumed_at, exp FROM approval_consumed ORDER BY rowid DESC LIMIT 1`).
		Scan(&r.jti, &r.approvalID, &r.tool, &r.argsHash, &r.node, &r.client, &r.consumedAt, &r.exp)
	if err != nil {
		t.Fatalf("read approval_consumed: %v", err)
	}
	return r
}
