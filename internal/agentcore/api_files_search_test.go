package agentcore

// Tests for GET /v1/files/search. They live next to api_files_test.go rather
// than inside it because that file is already at the rule-8 size budget.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

// newSearchFixture builds the tree the search assertions read. A search matches
// names only, so the fixture names are chosen to state what must and must not
// be found: two files matching "a", one nested file matching "b", a dot file, a
// dot directory and a name-matching symlink that points outside the root.
func newSearchFixture(t *testing.T) *fileFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	www := filepath.Join(root, "www")
	writeFixture(t, filepath.Join(www, "a.txt"), "a", 0o644)
	writeFixture(t, filepath.Join(www, "a.log"), "a", 0o644)
	writeFixture(t, filepath.Join(www, "sub", "b.log"), "b", 0o644)
	writeFixture(t, filepath.Join(www, ".hidden"), "hidden", 0o600)
	writeFixture(t, filepath.Join(www, ".git", "config"), "cfg", 0o600)
	// The link name matches the "a" query on purpose: following it would turn
	// the hit into /etc/passwd, and reporting it would hand the client a name
	// that the next request is guaranteed to reject.
	if err := os.Symlink("/etc/passwd", filepath.Join(www, "a.link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	return &fileFixture{root: root, s: newRootedAPIServer(t, root)}
}

// searchArgs omits empty values so a missing argument and an empty one take the
// same path through the handler, as they do over the wire.
func searchArgs(root, q, limit string) url.Values {
	v := url.Values{}
	if root != "" {
		v.Set("root", root)
	}
	if q != "" {
		v.Set("q", q)
	}
	if limit != "" {
		v.Set("limit", limit)
	}
	return v
}

func searchHits(t *testing.T, fx *fileFixture, args url.Values) agentapi.FileSearch {
	t.Helper()
	rec := apiGet(t, fx.s, apiPathFilesSearch, args)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.FileSearch](t, envelopeOf(t, rec))
}

func entryPaths(items []agentapi.FileEntry) []string {
	paths := make([]string, 0, len(items))
	for _, it := range items {
		paths = append(paths, it.Path)
	}
	return paths
}

func TestFileSearchMatchesNamesAndSkipsUnsafeEntries(t *testing.T) {
	fx := newSearchFixture(t)
	www := filepath.Join(fx.root, "www")

	// "A" is upper case on purpose: matching is case-insensitive.
	res := searchHits(t, fx, searchArgs(www, "A", ""))
	if res.Root != www || res.Query != "A" {
		t.Fatalf("root/query = %q/%q, want %q/A", res.Root, res.Query, www)
	}
	if res.Limit != fileListDefaultLimit || res.Truncated {
		t.Fatalf("limit=%d truncated=%v, want %d/false",
			res.Limit, res.Truncated, fileListDefaultLimit)
	}
	want := []string{filepath.Join(www, "a.log"), filepath.Join(www, "a.txt")}
	if got := entryPaths(res.Items); !slices.Equal(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
	for _, it := range res.Items {
		if !strings.HasPrefix(it.Path, www+string(filepath.Separator)) {
			t.Fatalf("hit %q is outside the search root", it.Path)
		}
		if strings.HasPrefix(it.Name, ".") || it.Name == "a.link" {
			t.Fatalf("unsafe hit leaked: %+v", it)
		}
	}

	// "b" also matches the directory "sub": a directory hit is what lets a
	// client drill down, and results stay sorted by path.
	res = searchHits(t, fx, searchArgs(www, "b", ""))
	want = []string{filepath.Join(www, "sub"), filepath.Join(www, "sub", "b.log")}
	if got := entryPaths(res.Items); !slices.Equal(got, want) {
		t.Fatalf("b hits = %v, want %v", got, want)
	}
	if !res.Items[0].Dir || res.Items[1].Dir {
		t.Fatalf("dir flags = %v/%v, want true/false", res.Items[0].Dir, res.Items[1].Dir)
	}
}

func TestFileSearchLimitTruncates(t *testing.T) {
	fx := newSearchFixture(t)
	www := filepath.Join(fx.root, "www")

	res := searchHits(t, fx, searchArgs(www, "a", "1"))
	if len(res.Items) != 1 || !res.Truncated || res.Limit != 1 {
		t.Fatalf("limit=1 -> %d items, truncated=%v, limit=%d",
			len(res.Items), res.Truncated, res.Limit)
	}
	// Over the ceiling is clamped, not rejected.
	if res = searchHits(t, fx, searchArgs(www, "a", "5000")); res.Limit != fileListMaxLimit {
		t.Fatalf("limit=5000 -> %d, want %d", res.Limit, fileListMaxLimit)
	}
}

func TestFileSearchRejectsBadRootAndQuery(t *testing.T) {
	fx := newSearchFixture(t)
	www := filepath.Join(fx.root, "www")
	cases := []struct {
		name   string
		args   url.Values
		status int
		code   string
		field  string
	}{
		{"missing root", searchArgs("", "a", ""), http.StatusUnprocessableEntity, "args_invalid", "root"},
		{"relative root", searchArgs("www", "a", ""), http.StatusUnprocessableEntity, "args_invalid", "root"},
		{"file root", searchArgs(filepath.Join(www, "a.txt"), "a", ""), http.StatusUnprocessableEntity, "args_invalid", "root"},
		{"empty query", searchArgs(www, "", ""), http.StatusUnprocessableEntity, "args_invalid", "q"},
		{"system root", searchArgs("/etc", "passwd", ""), http.StatusForbidden, "path_denied", ""},
		{"traversal root", searchArgs(fx.root+"/www/../data", "a", ""), http.StatusForbidden, "path_denied", ""},
		{"dot root", searchArgs(filepath.Join(www, ".git"), "config", ""), http.StatusForbidden, "path_denied", ""},
		{"gone root", searchArgs(filepath.Join(www, "nope"), "a", ""), http.StatusNotFound, "path_not_found", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := apiGet(t, fx.s, apiPathFilesSearch, tc.args)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			env := envelopeOf(t, rec)
			if env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("envelope = %+v", env)
			}
			if tc.field != "" {
				if got, _ := env.Error.Details["field"].(string); got != tc.field {
					t.Fatalf("details.field = %v, want %q", env.Error.Details["field"], tc.field)
				}
			}
			if tc.status == http.StatusForbidden && strings.Contains(rec.Body.String(), fx.root) {
				t.Fatalf("denial echoed the path: %s", rec.Body)
			}
		})
	}
}

// TestFileSearchSkipsDeniedHitsInsteadOfDenyingTheSearch pins the contract that
// one out-of-policy hit is dropped, not promoted to a 403 for the whole
// request. A real bind mount needs CAP_SYS_ADMIN, so the mount table is faked:
// the policy must treat www/sub as a nested mount and refuse everything under
// it, while the search still answers 200 with the hits it may show.
func TestFileSearchSkipsDeniedHitsInsteadOfDenyingTheSearch(t *testing.T) {
	fx := newSearchFixture(t)
	www := filepath.Join(fx.root, "www")
	table := filepath.Join(t.TempDir(), "mountinfo")
	body := "36 35 0:32 / / rw,relatime - ext4 /dev/sda1 rw\n" +
		fmt.Sprintf("41 36 0:33 / %s rw,relatime - ext4 /dev/sdb rw\n", filepath.Join(www, "sub"))
	if err := os.WriteFile(table, []byte(body), 0o644); err != nil {
		t.Fatalf("write mountinfo: %v", err)
	}
	fx.s.pol = policy.New(policy.Options{DataDir: fx.root, MountInfo: table})
	// The premise of this test: the fake table really does make the policy
	// refuse the subtree. Without this line a broken fixture would make the
	// assertions below pass for the wrong reason.
	if d := fx.s.pol.Decide(filepath.Join(www, "sub", "b.log"), policy.ModeRead); d.Allowed {
		t.Fatalf("fixture policy allows the nested mount: %+v", d)
	}

	res := searchHits(t, fx, searchArgs(www, "log", ""))
	if want := []string{filepath.Join(www, "a.log")}; !slices.Equal(entryPaths(res.Items), want) {
		t.Fatalf("hits = %v, want %v", entryPaths(res.Items), want)
	}
	// Both the directory and the file under the nested mount are refused, so
	// an empty result is still a 200.
	rec := apiGet(t, fx.s, apiPathFilesSearch, searchArgs(www, "b", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res = dataAs[agentapi.FileSearch](t, envelopeOf(t, rec))
	if len(res.Items) != 0 || res.Truncated {
		t.Fatalf("hits = %v, truncated=%v, want none", entryPaths(res.Items), res.Truncated)
	}
}

// TestFileSearchRoutesThroughGET is the routing and auth guard: the new case
// must not answer an unknown-method 404 and must not bypass the bearer token.
func TestFileSearchRoutesThroughGET(t *testing.T) {
	fx := newSearchFixture(t)
	args := searchArgs(filepath.Join(fx.root, "www"), "a", "")
	var rec *httptest.ResponseRecorder
	rec = apiGet(t, fx.s, apiPathFilesSearch, args)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	rec = apiDo(t, fx.s, http.MethodPost, apiPathFilesSearch+"?"+args.Encode(), apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	rec = apiDo(t, fx.s, http.MethodGet, apiPathFilesSearch+"?"+args.Encode(), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
}
