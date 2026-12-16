package agentcore

// M-1: FullRoot is the local administrator's capability, not every
// authenticated client's. The agent's static token keeps the whole
// filesystem; a read-only client JWT (P5b) stays on the managed allowlist, so
// a second panel cannot read state/secrets, the panel DB or the agent token
// through /v1/files.

import (
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
)

// newFullRootJWTServer mirrors a production agent (cmd/agent sets FullRoot)
// that also trusts one read-only client key.
func newFullRootJWTServer(t *testing.T) (*APIServer, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	writeFixture(t, filepath.Join(root, "www", "index.html"), "<h1>hi</h1>", 0o644)
	writeFixture(t, filepath.Join(root, "state", "secrets", "ssh.key"), "top-secret", 0o600)
	priv, pub := newClientJWTKey(t)
	keys := writeClientKeys(t, []clientKeyRecord{testClientRecord(pub)})
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		ClientKeysFile:  keys,
		Now:             clock.Now,
		Logger:          discardLogger(),
		DisableApproval: true,
		FullRoot:        true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s, root, signTestClientJWT(t, priv, testClientKID, nil)
}

// TestJWTClientCannotReachRootPaths is the negative half: every read surface
// that takes a caller path must answer 403 for the JWT where the static token
// answers 200.
func TestJWTClientCannotReachRootPaths(t *testing.T) {
	s, root, token := newFullRootJWTServer(t)
	secret := filepath.Join(root, "state", "secrets", "ssh.key")
	dbPath := filepath.Join(root, "state", "saopanel.db")

	// The local administrator still gets the whole filesystem.
	if rec := apiDo(t, s, http.MethodGet, contentURL(secret), apiTestToken, "req_root_static"); rec.Code != http.StatusOK {
		t.Fatalf("static content = %d, want 200 (%s)", rec.Code, rec.Body)
	}

	cases := []struct {
		name string
		url  string
		code string
		why  string
	}{
		{"content secrets", contentURL(secret), "path_denied", "outside_zones"},
		{"content panel db", contentURL(dbPath), "path_denied", "non_grantable"},
		{"download secrets", apiPathFilesDownload + "?" + pathQuery(secret).Encode(), "path_denied", "outside_zones"},
		{"stat secrets", apiPathFilesStat + "?" + pathQuery(secret).Encode(), "path_denied", "outside_zones"},
		{"properties secrets", apiPathFilesProperties + "?" + pathQuery(secret).Encode(), "path_denied", "outside_zones"},
		{"list secrets", apiPathFiles + "?" + pathQuery(filepath.Join(root, "state", "secrets")).Encode(), "path_denied", "outside_zones"},
		{"search secrets", apiPathFilesSearch + "?" + url.Values{
			"root": {filepath.Join(root, "state", "secrets")}, "q": {"ssh"},
		}.Encode(), "path_denied", "outside_zones"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := apiDo(t, s, http.MethodGet, tc.url, token, "req_root_jwt_"+tc.name)
			err := wantAPIError(t, rec, http.StatusForbidden, tc.code)
			if got, _ := err.Details["reason"].(string); got != tc.why {
				t.Fatalf("reason = %q, want %q (%s)", got, tc.why, rec.Body)
			}
		})
	}
}

// TestJWTClientKeepsManagedAllowlist is the positive half: the JWT did not
// lose the tree it could read before P9.
func TestJWTClientKeepsManagedAllowlist(t *testing.T) {
	s, root, token := newFullRootJWTServer(t)

	rec := apiDo(t, s, http.MethodGet, contentURL(filepath.Join(root, "www", "index.html")), token, "req_jwt_www")
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>hi</h1>" {
		t.Fatalf("jwt managed read = %d %q", rec.Code, rec.Body)
	}

	rec = apiDo(t, s, http.MethodGet, apiPathFilesRoots, token, "req_jwt_roots")
	if rec.Code != http.StatusOK {
		t.Fatalf("jwt roots = %d (%s)", rec.Code, rec.Body)
	}
	roots := dataAs[agentapi.FileRoots](t, envelopeOf(t, rec))
	want := filepath.Join(root, "www")
	found := false
	for _, r := range roots.Roots {
		if r.Path == "/" {
			t.Fatalf("jwt was offered the full-root root: %+v", roots.Roots)
		}
		if r.Path == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("jwt roots = %+v, want the managed %s", roots.Roots, want)
	}
}
