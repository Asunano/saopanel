package agentcore

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/paths"
)

func TestAPIAuthRejections(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})

	cases := []struct {
		name   string
		header string
		code   string
	}{
		{"missing", "", "unauthenticated"},
		{"wrong_scheme", "Basic " + apiTestToken, "unauthenticated"},
		{"wrong_token", "Bearer 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdee", "token_invalid"},
		{"empty_token", "Bearer ", "unauthenticated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, apiPathHealth, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			env := envelopeOf(t, rec)
			if env.OK || env.Data != nil || env.Error == nil {
				t.Fatalf("envelope = %+v", env)
			}
			if env.Error.Code != tc.code {
				t.Fatalf("code = %q, want %q", env.Error.Code, tc.code)
			}
			if env.Error.RequestID != env.RequestID || env.RequestID == "" {
				t.Fatalf("request ids disagree: %+v", env)
			}
			if strings.Contains(rec.Body.String(), apiTestToken) {
				t.Fatal("the response must never echo the token")
			}
		})
	}
}

func TestAPIIdentityMapping(t *testing.T) {
	auth, err := newAPIAuth(writeTokenFile(t, apiTestToken, 0o600), nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, apiPathHealth, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	ident, code, _ := auth.authenticate(req)
	if code != "" {
		t.Fatalf("authenticate code = %q", code)
	}
	if ident.ClientID != "local" || ident.Sub != "static" || ident.Role != "admin" {
		t.Fatalf("identity = %+v", ident)
	}
	if len(ident.Scopes) != 1 || ident.Scopes[0] != "local-admin" || ident.Auth != "static" {
		t.Fatalf("identity = %+v", ident)
	}
	ctx := withAPIIdentity(context.Background(), ident)
	if got, ok := APIIdentityFromContext(ctx); !ok || got.ClientID != "local" {
		t.Fatalf("context identity = %+v, ok = %v", got, ok)
	}
	if _, ok := APIIdentityFromContext(context.Background()); ok {
		t.Fatal("a request that never authenticated must have no identity")
	}
}

func TestAPITokenFileCreatedAndReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "api.token")
	agent := &Agent{opts: Options{Version: "0.2.0"}, id: "n_token"}

	s, err := NewAPIServer(agent, APIOptions{Listen: "127.0.0.1:0", TokenFile: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("token file missing: %v", err)
	}
	// 0640: the panel's group reads the credential, nobody else may
	// (path-model §4).
	if perm := fi.Mode().Perm(); perm != 0o640 {
		t.Fatalf("token file mode = %04o, want 0640", perm)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))
	if len(token) != hex.EncodedLen(32) {
		t.Fatalf("token length = %d, want 64 hex chars", len(token))
	}
	if _, err := hex.DecodeString(token); err != nil {
		t.Fatalf("token is not hex: %v", err)
	}
	// The generated token authenticates.
	rec := apiDo(t, s, http.MethodGet, apiPathHealth, token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status with generated token = %d, want 200", rec.Code)
	}

	// A restart reuses the file instead of minting a new credential.
	again, err := NewAPIServer(agent, APIOptions{Listen: "127.0.0.1:0", TokenFile: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if rec := apiDo(t, again, http.MethodGet, apiPathHealth, token, ""); rec.Code != http.StatusOK {
		t.Fatalf("reused token rejected: %d", rec.Code)
	}
}

func TestAPIAuthTokenWideModeFailsClosed(t *testing.T) {
	// 0640 is the documented mode; anything wider than "group read" is a leak.
	for _, mode := range []os.FileMode{0o644, 0o660, 0o664, 0o600 | 0o007} {
		path := writeTokenFile(t, apiTestToken, mode)
		if _, err := NewAPIServer(&Agent{id: "n_x"}, APIOptions{TokenFile: path, Logger: discardLogger()}); err == nil {
			t.Fatalf("token file mode %04o must stop the API from starting", mode)
		}
	}
}

func TestAPIAuthTokenEmptyFileFailsClosed(t *testing.T) {
	path := writeTokenFile(t, "   ", 0o600)
	if _, err := NewAPIServer(&Agent{id: "n_x"}, APIOptions{TokenFile: path, Logger: discardLogger()}); err == nil {
		t.Fatal("an empty token file must fail closed")
	}
}

// assertMode is the permission assertion the P4 contract is made of.
func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %04o, want %04o", path, got, want)
	}
}

// assertStickyDir pins both halves of a directory mode. FileMode.Perm() masks
// the sticky bit away, and os.Chmod(path, 0o1770) silently drops it too (Go
// reads the sticky bit from os.ModeSticky), so a test that only compared
// Perm() would pass on a directory the panel can use to rename agent.yaml.
// perm is the permission half; the sticky bit is required on top of it.
func assertStickyDir(t *testing.T, path string, perm os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := fi.Mode().Perm(); got != perm {
		t.Fatalf("%s mode = %04o, want %04o", path, got, perm)
	}
	if fi.Mode()&os.ModeSticky == 0 {
		t.Fatalf("%s mode = %v, want the sticky bit set (%04o + sticky)", path, fi.Mode(), perm)
	}
}

// TestAPIAuthTokenCreated0640WithoutGroup: creation must leave 0640 even on a
// machine with no saopanel group. The chown to root:saopanel is the installer's
// job (and the group's presence is what makes it possible), so the mode alone
// has to be right here.
func TestAPIAuthTokenCreated0640WithoutGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.token")
	if _, err := newAPIAuth(path, discardLogger()); err != nil {
		t.Fatalf("newAPIAuth: %v", err)
	}
	assertMode(t, path, 0o640)
}

// TestAPIAuthTokenLayoutDir1770: the layout's own etc/agent is widened to 1770
// so the panel can enter it, read api.token and create panel_ed25519.pub, while
// the sticky bit denies it the rename/unlink of agent.yaml and token that a
// plain 0770 would allow. The root here is a temp directory, so the chown is
// skipped: a test host has no saopanel group and the agent does not need root to
// fix the mode.
//
// The directory is pre-created 0700, which is what an install predating the
// panel/agent split has: loading the token must repair it in place.
func TestAPIAuthTokenLayoutDir1770(t *testing.T) {
	root := t.TempDir()
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })

	dir := filepath.Join(root, "etc", "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("prepare etc/agent: %v", err)
	}
	auth, err := newAPIAuth("", discardLogger())
	if err != nil {
		t.Fatalf("newAPIAuth: %v", err)
	}
	if len(auth.token) != hex.EncodedLen(32) {
		t.Fatalf("token length = %d, want 64 hex chars", len(auth.token))
	}
	assertStickyDir(t, dir, 0o770)
	assertMode(t, paths.AgentAPIToken(), 0o640)

	// The same credential is still accepted after the repair — a widened file is
	// this node's token, not a new one.
	req := httptest.NewRequest(http.MethodGet, apiPathHealth, nil)
	req.Header.Set("Authorization", "Bearer "+string(auth.token))
	if _, code, _ := auth.authenticate(req); code != "" {
		t.Fatalf("authenticate after repair: %q", code)
	}
}

// TestAPIAuthTokenCustomPathLeavesDir: a token file at a path the operator
// configured keeps the mode of the directory it was put in. The agent owns
// etc/agent; it does not own somebody else's directory.
func TestAPIAuthTokenCustomPathLeavesDir(t *testing.T) {
	// 0750 and not the temp-dir default: MkdirTemp's mode follows the umask, and
	// the point of this test is that the agent leaves an operator's mode alone.
	dir := filepath.Join(t.TempDir(), "operator-dir")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("prepare %s: %v", dir, err)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatalf("chmod %s: %v", dir, err)
	}
	path := filepath.Join(dir, "api.token")
	if _, err := newAPIAuth(path, discardLogger()); err != nil {
		t.Fatalf("newAPIAuth: %v", err)
	}
	assertMode(t, path, 0o640)
	assertMode(t, dir, 0o750)
}

// TestAPIAuthTokenExisting0600IsRepaired: an upgrade keeps the credential but has
// to widen it for the panel's group, otherwise every node call answers 503
// (the P4 Docker smoke defect).
func TestAPIAuthTokenExisting0600IsRepaired(t *testing.T) {
	path := writeTokenFile(t, apiTestToken, 0o600)
	auth, err := newAPIAuth(path, discardLogger())
	if err != nil {
		t.Fatalf("newAPIAuth: %v", err)
	}
	if string(auth.token) != apiTestToken {
		t.Fatalf("token changed on repair: %q", string(auth.token))
	}
	assertMode(t, path, 0o640)

	// A second load of the repaired file is a no-op, not an error.
	if _, err := newAPIAuth(path, discardLogger()); err != nil {
		t.Fatalf("second load: %v", err)
	}
	assertMode(t, path, 0o640)
}

// TestAPIAuthTokenOwnershipIsDocumented pins the half of the contract Go cannot
// enforce: the group does not exist unless install.sh (or the image) creates it,
// and the modes the agent enforces have to be the ones the docs state.
func TestAPIAuthTokenOwnershipIsDocumented(t *testing.T) {
	want := []struct {
		file, text, why string
	}{
		{"../../deploy/entrypoint.sh", `mkdir -p "$ROOT/etc/agent"`, "the container must create etc/agent before either process starts"},
		{"../../deploy/entrypoint.sh", `chown root:saopanel "$ROOT/etc/agent"`, "the directory is root:saopanel, not saopanel:saopanel"},
		{"../../deploy/entrypoint.sh", `chmod 1770 "$ROOT/etc/agent"`, "the panel enters the directory through the group; sticky denies it the rename"},
		{"../../deploy/install.sh", `chown root:"$SVC_USER" "$AGENT_ETC_DIR"`, "a host install hands the directory to the panel's group, still root-owned"},
		{"../../deploy/install.sh", `chmod 1770 "$AGENT_ETC_DIR"`, "a host install widens etc/agent for the panel, with the sticky bit"},
		{"../../deploy/install.sh", `-$AGENT_ETC_DIR`, "the panel unit must be allowed to write its public key under ProtectSystem=strict"},
		{"../../internal/agentcore/api_auth.go", "apiTokenDirMode = 0o1770 | os.ModeSticky", "FileMode needs os.ModeSticky: 0o1770 alone is masked down to 0770"},
		{"../../docs/design/path-model.md", "| `etc/agent/` | root:saopanel | 1770（sticky） |", "path-model §4 states the directory mode"},
		{"../../docs/design/path-model.md", "| `etc/agent/api.token` | root:saopanel | 0640 |", "path-model §4 states the token mode"},
		{"../../docs/design/path-model.md", "| `etc/agent/agent.yaml`、`etc/agent/token` | root:root | 0600 |", "the node identity stays root-only"},
		{"../../docs/design/agent-api.md", "`0640 root:saopanel`", "agent-api §3.4 states the credential's mode"},
	}
	for _, c := range want {
		body, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		if !strings.Contains(string(body), c.text) {
			t.Fatalf("%s does not contain %q (%s)", c.file, c.text, c.why)
		}
	}

	// The old models must be gone: a root-only directory is what broke the panel
	// (D1), and a group-writable directory without the sticky bit lets the panel
	// rename the node identity it cannot read (D1b).
	for _, c := range []struct{ file, text string }{
		{"../../docs/design/path-model.md", "| `etc/agent/` | root:root | 0700 |"},
		{"../../deploy/entrypoint.sh", `chown -R saopanel:saopanel "$ROOT/etc/agent"`},
		{"../../deploy/entrypoint.sh", `chmod 0770 "$ROOT/etc/agent"`},
		{"../../deploy/install.sh", `chmod 0770 "$AGENT_ETC_DIR"`},
		{"../../internal/agentcore/api_auth.go", "apiTokenDirMode = 0o770"},
	} {
		body, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		if strings.Contains(string(body), c.text) {
			t.Fatalf("%s still says %q", c.file, c.text)
		}
	}
}
