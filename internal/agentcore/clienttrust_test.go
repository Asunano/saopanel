package agentcore

// P5b tests for read-only client JWTs: the trust file, the auth fallback and
// the method gate. The static token fixture is shared with api_auth_test.go.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/clientjwt"
)

const testClientKID = "pk_test_client"

// newClientJWTKey generates the panel-side key pair; the public half is what
// client_keys.json carries.
func newClientJWTKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	return priv, base64.RawURLEncoding.EncodeToString(pub)
}

// writeClientKeys writes one trust copy the way the panel would: 0600, plain
// JSON array of records.
func writeClientKeys(t *testing.T, records []clientKeyRecord) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), clientKeysFilename)
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatalf("marshal client keys: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write client keys: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod client keys: %v", err)
	}
	return path
}

// testClientRecord grants one read-only key the agent fixture's node.
func testClientRecord(publicKey string) clientKeyRecord {
	return clientKeyRecord{
		KID: testClientKID, ClientID: "pc_test", PublicKey: publicKey,
		Scopes: []string{"*:read"}, NodeIDs: []string{"n_test"}, Enabled: true,
	}
}

// signTestClientJWT mints a token around apiTestNow, the fixture server's clock.
func signTestClientJWT(t *testing.T, priv ed25519.PrivateKey, kid string, mutate func(*clientjwt.Claims)) string {
	t.Helper()
	claims := clientjwt.Claims{
		Issuer: "panel", Audience: "agent:n_test", Subject: "user:alice",
		ClientID: "pc_test", Role: "viewer", Scopes: []string{"*:read"},
		NodeID: "n_test", IssuedAt: apiTestNow.Add(-30 * time.Second).Unix(),
		ExpiresAt: apiTestNow.Add(5 * time.Minute).Unix(), JTI: "jti_p5b",
	}
	if mutate != nil {
		mutate(&claims)
	}
	token, err := clientjwt.SignWithKID(priv, kid, claims)
	if err != nil {
		t.Fatalf("sign client jwt: %v", err)
	}
	return token
}

// newJWTTestServerAt builds a rooted server (so the mkdir route is wired) with
// an explicit trust file. Empty clientKeysFile exercises the layout default.
func newJWTTestServerAt(t *testing.T, root, clientKeysFile string, logger *slog.Logger) *APIServer {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "www"), 0o755); err != nil {
		t.Fatalf("prepare www: %v", err)
	}
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		ClientKeysFile:  clientKeysFile,
		Now:             clock.Now,
		Logger:          logger,
		DisableApproval: true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s
}

func newJWTTestServer(t *testing.T, clientKeysFile string) (*APIServer, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	return newJWTTestServerAt(t, root, clientKeysFile, discardLogger()), root
}

// TestClientJWTReadOnly covers the whole accepted path: a trusted token reads,
// the same token cannot write, and the static token still can.
func TestClientJWTReadOnly(t *testing.T) {
	priv, pub := newClientJWTKey(t)
	s, root := newJWTTestServer(t, writeClientKeys(t, []clientKeyRecord{testClientRecord(pub)}))
	token := signTestClientJWT(t, priv, testClientKID, nil)

	req := httptest.NewRequest(http.MethodGet, apiPathHealth, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	ident, code, msg := s.auth.authenticate(req)
	if code != "" {
		t.Fatalf("authenticate code = %q (%s)", code, msg)
	}
	if ident.ClientID != "pc_test" || ident.Sub != "user:alice" || ident.Role != "reader" ||
		ident.Auth != "jwt" || len(ident.Scopes) != 1 || ident.Scopes[0] != "*:read" {
		t.Fatalf("identity = %+v", ident)
	}

	if rec := apiDo(t, s, http.MethodGet, apiPathHealth, token, "req_jwt_health"); rec.Code != http.StatusOK {
		t.Fatalf("JWT GET status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	rec := apiDo(t, s, http.MethodPost, apiPathFilesDirectories, token, "req_jwt_write")
	err := wantAPIError(t, rec, http.StatusForbidden, "scope_denied")
	if err.Message != "read-only client" {
		t.Fatalf("message = %q, want read-only client", err.Message)
	}

	body := jsonBytes(t, agentapi.FileMkdirRequest{Path: filepath.Join(root, "www", "static-ok"), Mode: "0755"})
	rec = apiWriteBody(t, s, http.MethodPost, apiPathFilesDirectories, apiTestToken, body,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("static POST status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
}

// TestClientJWTRejections pins every trust check to the same 401 token_invalid:
// wrong node, wrong signature, expiry, per-key node scope, disabled key and an
// unknown kid must not be distinguishable to the caller.
func TestClientJWTRejections(t *testing.T) {
	priv, pub := newClientJWTKey(t)
	otherPriv, _ := newClientJWTKey(t)

	otherNode := testClientRecord(pub)
	otherNodeRecord := testClientRecord(pub)
	otherNodeRecord.NodeIDs = []string{"node-other"}
	disabled := testClientRecord(pub)
	disabled.Enabled = false

	cases := []struct {
		name    string
		records []clientKeyRecord
		token   func() string
	}{
		{"wrong_node", []clientKeyRecord{testClientRecord(pub)}, func() string {
			return signTestClientJWT(t, priv, testClientKID, func(c *clientjwt.Claims) {
				c.Audience, c.NodeID = "agent:node-other", "node-other"
			})
		}},
		{"wrong_signature", []clientKeyRecord{testClientRecord(pub)}, func() string {
			return signTestClientJWT(t, otherPriv, testClientKID, nil)
		}},
		{"expired", []clientKeyRecord{testClientRecord(pub)}, func() string {
			return signTestClientJWT(t, priv, testClientKID, func(c *clientjwt.Claims) {
				c.IssuedAt = apiTestNow.Add(-10 * time.Minute).Unix()
				c.ExpiresAt = apiTestNow.Add(-2 * time.Minute).Unix()
			})
		}},
		{"node_ids_mismatch", []clientKeyRecord{otherNodeRecord}, func() string {
			return signTestClientJWT(t, priv, testClientKID, nil)
		}},
		{"disabled", []clientKeyRecord{disabled}, func() string {
			return signTestClientJWT(t, priv, testClientKID, nil)
		}},
		{"unknown_kid", []clientKeyRecord{otherNode}, func() string {
			return signTestClientJWT(t, priv, "pk_unknown", nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newJWTTestServer(t, writeClientKeys(t, tc.records))
			rec := apiDo(t, s, http.MethodGet, apiPathHealth, tc.token(), "")
			wantAPIError(t, rec, http.StatusUnauthorized, "token_invalid")
		})
	}
}

// TestClientKeysMissingEmptyOrMalformedKeepsStatic: the trust file is optional.
// No usable trust list closes JWTs only; the break-glass token must still work.
func TestClientKeysMissingEmptyOrMalformedKeepsStatic(t *testing.T) {
	priv, _ := newClientJWTKey(t)
	token := signTestClientJWT(t, priv, testClientKID, nil)

	cases := []struct {
		name     string
		contents string
		write    bool
	}{
		{"missing", "", false},
		{"empty_array", "[]", true},
		{"malformed", "{not json", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), clientKeysFilename)
			if tc.write {
				if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
					t.Fatalf("write trust file: %v", err)
				}
			}
			var logs bytes.Buffer
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatalf("eval tempdir: %v", err)
			}
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			s := newJWTTestServerAt(t, root, path, logger)

			if rec := apiDo(t, s, http.MethodGet, apiPathHealth, token, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("JWT status without trust = %d, want 401 (%s)", rec.Code, rec.Body)
			}
			if rec := apiDo(t, s, http.MethodGet, apiPathHealth, apiTestToken, ""); rec.Code != http.StatusOK {
				t.Fatalf("static status = %d, want 200 (%s)", rec.Code, rec.Body)
			}
			if tc.name == "malformed" && !strings.Contains(logs.String(), "malformed") {
				t.Fatalf("malformed trust file was not logged: %s", logs.String())
			}
		})
	}
}

// TestClientKeysDefaultPath proves the option is optional: etc/agent under the
// process root is the same path the panel writes.
func TestClientKeysDefaultPath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })

	priv, pub := newClientJWTKey(t)
	dir := filepath.Join(root, "etc", "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("prepare etc/agent: %v", err)
	}
	raw, err := json.Marshal([]clientKeyRecord{testClientRecord(pub)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.AgentDir(), clientKeysFilename), raw, 0o600); err != nil {
		t.Fatalf("write default trust file: %v", err)
	}

	s := newJWTTestServerAt(t, root, "", discardLogger())
	token := signTestClientJWT(t, priv, testClientKID, nil)
	if rec := apiDo(t, s, http.MethodGet, apiPathHealth, token, ""); rec.Code != http.StatusOK {
		t.Fatalf("default-path JWT status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
}

func TestClientTrustReplaceHotReload(t *testing.T) {
	priv, pub := newClientJWTKey(t)
	path := filepath.Join(t.TempDir(), clientKeysFilename)
	trust := newClientTrust(path, func() time.Time { return apiTestNow }, slog.Default())
	if _, err := trust.Verify(signTestClientJWT(t, priv, testClientKID, nil), "n_test"); err == nil {
		t.Fatal("empty trust accepted a JWT")
	}
	if err := trust.Replace([]clientKeyRecord{testClientRecord(pub)}); err != nil {
		t.Fatal(err)
	}
	if _, err := trust.Verify(signTestClientJWT(t, priv, testClientKID, nil), "n_test"); err != nil {
		t.Fatalf("JWT after Replace: %v", err)
	}
	if got := trust.Records(); len(got) != 1 || got[0].KID != testClientKID {
		t.Fatalf("records = %+v", got)
	}
}
