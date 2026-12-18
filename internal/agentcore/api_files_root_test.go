package agentcore

// P9-5: the full-root file surface. The fixture opts into APIOptions.FullRoot;
// the allowlist fixtures elsewhere keep the zero value so both contracts are
// pinned at once.

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

func newFullRootAPIServer(t *testing.T, root string) *APIServer {
	t.Helper()
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_root", name: "root-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile: writeTokenFile(t, apiTestToken, 0o600),
		Now:       clock.Now,
		Logger:    discardLogger(),
		// The root-surface tests exercise paths, not the approval protocol.
		DisableApproval: true,
		FullRoot:        true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s
}

// rootSpace is a data root plus a sibling tree that is outside every managed
// grant: exactly the path the old policy refused.
type rootSpace struct {
	data    string
	outside string
	s       *APIServer
}

func newRootSpace(t *testing.T) *rootSpace {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &rootSpace{data: data, outside: outside, s: newFullRootAPIServer(t, data)}
}

func (r *rootSpace) write(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFullRootRootsAndHiddenListing(t *testing.T) {
	r := newRootSpace(t)
	r.write(t, filepath.Join(r.outside, ".secret"), "hidden")
	r.write(t, filepath.Join(r.outside, "id_rsa"), "key")
	r.write(t, filepath.Join(r.outside, "api.token"), "token")
	r.write(t, filepath.Join(r.outside, "saopanel.db"), "db")
	r.write(t, filepath.Join(r.outside, "visible.txt"), "v")

	rec := apiGet(t, r.s, apiPathFilesRoots, nil)
	roots := dataAs[agentapi.FileRoots](t, envelopeOf(t, rec))
	if len(roots.Roots) != 1 || roots.Roots[0].Path != "/" ||
		roots.Roots[0].Zone != string(policy.ZoneRoot) || !roots.Roots[0].Write {
		t.Fatalf("roots = %+v", roots.Roots)
	}

	q := pathQuery(r.outside)
	q.Set("hidden", "1")
	rec = apiGet(t, r.s, apiPathFiles, q)
	list := dataAs[agentapi.FileList](t, envelopeOf(t, rec))
	byName := make(map[string]agentapi.FileEntry)
	for _, item := range list.Items {
		byName[item.Name] = item
	}
	if byName[".secret"].Name != ".secret" {
		t.Fatalf("hidden entry missing: %+v", list.Items)
	}
	if !byName["id_rsa"].Sensitive {
		t.Fatalf("id_rsa not marked sensitive: %+v", byName["id_rsa"])
	}
	for _, name := range []string{"api.token", "saopanel.db"} {
		if !byName[name].Sensitive {
			t.Fatalf("%s not marked sensitive: %+v", name, byName[name])
		}
	}
	if byName["visible.txt"].Sensitive {
		t.Fatalf("ordinary file marked sensitive: %+v", byName["visible.txt"])
	}

	rec = apiGet(t, r.s, apiPathFiles, pathQuery(r.outside))
	list = dataAs[agentapi.FileList](t, envelopeOf(t, rec))
	for _, item := range list.Items {
		if item.Name == ".secret" {
			t.Fatal("dot entry leaked without hidden=1")
		}
	}
	if list.HiddenCount != 1 {
		t.Fatalf("hidden_count = %d, want 1", list.HiddenCount)
	}
}

func TestFullRootReadWriteOutsideManagedRoot(t *testing.T) {
	r := newRootSpace(t)
	target := filepath.Join(r.outside, "new", "file.txt")

	rec := apiWriteBody(t, r.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("root-write"), map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusOK {
		t.Fatalf("write outside managed root: %d (%s)", rec.Code, rec.Body)
	}
	rec = apiGet(t, r.s, apiPathFilesContent, pathQuery(target))
	if rec.Code != http.StatusOK || rec.Body.String() != "root-write" {
		t.Fatalf("read back: %d %q", rec.Code, rec.Body.String())
	}
	rec = apiGet(t, r.s, apiPathFilesStat, pathQuery(target))
	entry := dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if entry.Size != int64(len("root-write")) || entry.Perm == "" {
		t.Fatalf("stat = %+v", entry)
	}
}

func TestFullRootResolvesSymlinks(t *testing.T) {
	r := newRootSpace(t)
	target := r.write(t, filepath.Join(r.outside, "target.txt"), "target")
	link := filepath.Join(r.outside, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	rec := apiGet(t, r.s, apiPathFilesStat, pathQuery(link))
	if rec.Code != http.StatusOK {
		t.Fatalf("stat link: %d (%s)", rec.Code, rec.Body)
	}
	entry := dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if !entry.Symlink || entry.LinkTarget != target {
		t.Fatalf("link entry = %+v", entry)
	}
	rec = apiGet(t, r.s, apiPathFilesContent, pathQuery(link))
	if rec.Code != http.StatusOK || rec.Body.String() != "target" {
		t.Fatalf("read link: %d %q", rec.Code, rec.Body.String())
	}
}

func TestFullRootRejectsSymlinkLoopAndNUL(t *testing.T) {
	r := newRootSpace(t)
	loop := filepath.Join(r.outside, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	rec := apiGet(t, r.s, apiPathFilesStat, pathQuery(loop))
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")

	rec = apiGet(t, r.s, apiPathFilesStat, url.Values{"path": {r.outside + "/a\x00b"}})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
}

func TestFullRootDotDotIsNormalized(t *testing.T) {
	r := newRootSpace(t)
	r.write(t, filepath.Join(r.outside, "sub", "a.txt"), "a")
	path := r.outside + "/sub/../sub/./a.txt"
	rec := apiGet(t, r.s, apiPathFilesContent, pathQuery(path))
	if rec.Code != http.StatusOK || rec.Body.String() != "a" {
		t.Fatalf("dotdot read: %d %q", rec.Code, rec.Body.String())
	}
}

func TestFileTouchCreatesEmptyAndRefusesExisting(t *testing.T) {
	r := newRootSpace(t)
	target := filepath.Join(r.outside, "empty.txt")
	rec := apiWriteJSON(t, r.s, apiPathFilesTouch, map[string]string{"path": target})
	if rec.Code != http.StatusOK {
		t.Fatalf("touch: %d (%s)", rec.Code, rec.Body)
	}
	info, err := os.Stat(target)
	if err != nil || info.Size() != 0 {
		t.Fatalf("touched file: %v size=%d", err, info.Size())
	}
	rec = apiWriteJSON(t, r.s, apiPathFilesTouch, map[string]string{"path": target})
	wantAPIError(t, rec, http.StatusConflict, "path_exists")
}

func TestBatchCopyMoveRename(t *testing.T) {
	r := newRootSpace(t)
	srcDir := filepath.Join(r.outside, "tree")
	r.write(t, filepath.Join(srcDir, "a.txt"), "a")
	r.write(t, filepath.Join(srcDir, "sub", "b.txt"), "b")
	destDir := filepath.Join(r.outside, "dest")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}

	rec := apiWriteJSON(t, r.s, apiPathFilesCopy, apiFileTransferRequest{
		Paths: []string{srcDir}, Dest: destDir,
	})
	result := dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if rec.Code != http.StatusOK || result.Succeeded != 1 {
		t.Fatalf("copy tree: %d %+v", rec.Code, result)
	}
	if _, err := os.Stat(filepath.Join(destDir, "tree", "sub", "b.txt")); err != nil {
		t.Fatalf("tree copy missing nested file: %v", err)
	}

	rec = apiWriteJSON(t, r.s, apiPathFilesCopy, apiFileTransferRequest{
		Paths: []string{srcDir}, Dest: destDir, Conflict: conflictRename,
	})
	result = dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 1 || result.Items[0].Dest != filepath.Join(destDir, "tree (1)") {
		t.Fatalf("rename conflict = %+v", result)
	}

	file := r.write(t, filepath.Join(r.outside, "move.txt"), "m")
	moveDir := filepath.Join(r.outside, "moved")
	if err := os.MkdirAll(moveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec = apiWriteJSON(t, r.s, apiPathFilesMove, apiFileTransferRequest{
		Paths: []string{file}, Dest: moveDir,
	})
	result = dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 1 {
		t.Fatalf("move = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(moveDir, "move.txt")); err != nil {
		t.Fatalf("moved file missing: %v", err)
	}

	rec = apiWriteJSON(t, r.s, apiPathFilesRename, apiFileTransferRequest{
		Items: []agentapi.FileRename{
			{Path: filepath.Join(moveDir, "move.txt"), Name: "renamed.txt"},
			{Path: filepath.Join(srcDir, "a.txt"), Name: "a-new.txt"},
		},
	})
	result = dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 2 {
		t.Fatalf("batch rename = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(moveDir, "renamed.txt")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
}

func TestBatchDeleteTrashAndPermanent(t *testing.T) {
	r := newRootSpace(t)
	one := r.write(t, filepath.Join(r.outside, "one.txt"), "1")
	two := r.write(t, filepath.Join(r.outside, "two.txt"), "2")

	rec := apiWriteJSON(t, r.s, apiPathFilesDeleteBatch, apiFileDeleteBatchRequest{
		Paths: []string{one, two},
	})
	result := dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 2 || result.Items[0].TrashID == "" {
		t.Fatalf("trash delete = %+v", result)
	}
	for _, path := range []string{one, two} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after trash delete", path)
		}
	}

	tree := filepath.Join(r.outside, "perm")
	r.write(t, filepath.Join(tree, "x.txt"), "x")
	rec = apiWriteJSON(t, r.s, apiPathFilesDeleteBatch, apiFileDeleteBatchRequest{
		Paths: []string{tree}, Permanent: true,
	})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "confirm_required")
	rec = apiWriteJSON(t, r.s, apiPathFilesDeleteBatch, apiFileDeleteBatchRequest{
		Paths: []string{tree}, Permanent: true, Confirm: permanentConfirm,
	})
	result = dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 1 {
		t.Fatalf("permanent delete = %+v", result)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("permanent delete left %s", tree)
	}
}

func TestFilePropertiesReportsOwnerAndType(t *testing.T) {
	r := newRootSpace(t)
	target := r.write(t, filepath.Join(r.outside, "id_rsa"), "key")
	rec := apiGet(t, r.s, apiPathFilesProperties, pathQuery(target))
	if rec.Code != http.StatusOK {
		t.Fatalf("properties: %d (%s)", rec.Code, rec.Body)
	}
	props := dataAs[agentapi.FileProperties](t, envelopeOf(t, rec))
	if props.Type != "file" || !props.Readable || !props.Writable || !props.Sensitive {
		t.Fatalf("properties = %+v", props)
	}
	if props.Owner == "" || props.Group == "" {
		t.Fatalf("owner/group missing: %+v", props)
	}
}

func TestFileSensitiveMarkerPaths(t *testing.T) {
	want := []string{
		"/opt/saopanel/state/secrets", "/opt/saopanel/state/secrets/agent.token",
		"/root/.ssh/id_rsa", "/root/.ssh", "/etc/shadow", "/etc/gshadow",
		"/srv/site/.env", "/srv/site/.env.production", "/srv/site/server.pem",
		"/srv/site/tls.key", "/home/u/client_keys.json",
		"/opt/saopanel/etc/agent/api.token", "/opt/saopanel/state/node.token",
		"/opt/saopanel/state/saopanel.db", "/opt/saopanel/state/node.db",
	}
	for _, path := range want {
		if !fileSensitive(path) {
			t.Fatalf("%s must be marked sensitive", path)
		}
	}
	for _, path := range []string{"/srv/site/index.html", "/etc/hosts", "/root/notes.txt"} {
		if fileSensitive(path) {
			t.Fatalf("%s must not be marked sensitive", path)
		}
	}
}

func TestBatchCopyConflictPolicies(t *testing.T) {
	r := newRootSpace(t)
	src := r.write(t, filepath.Join(r.outside, "conflict.txt"), "new")
	dest := filepath.Join(r.outside, "dest")
	r.write(t, filepath.Join(dest, "conflict.txt"), "old")

	rec := apiWriteJSON(t, r.s, apiPathFilesCopy, apiFileTransferRequest{
		Paths: []string{src}, Dest: dest, Conflict: conflictSkip,
	})
	result := dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Skipped != 1 || result.Succeeded != 0 {
		t.Fatalf("skip = %+v", result)
	}
	if body, _ := os.ReadFile(filepath.Join(dest, "conflict.txt")); string(body) != "old" {
		t.Fatalf("skip overwrote: %q", body)
	}

	rec = apiWriteJSON(t, r.s, apiPathFilesCopy, apiFileTransferRequest{
		Paths: []string{src}, Dest: dest, Conflict: conflictOverwrite,
	})
	result = dataAs[apiFileTransferResult](t, envelopeOf(t, rec))
	if result.Succeeded != 1 {
		t.Fatalf("overwrite = %+v", result)
	}
	if body, _ := os.ReadFile(filepath.Join(dest, "conflict.txt")); string(body) != "new" {
		t.Fatalf("overwrite kept old content: %q", body)
	}
}

func TestFileListOffsetPage(t *testing.T) {
	r := newRootSpace(t)
	for i := 0; i < 5; i++ {
		r.write(t, filepath.Join(r.outside, string(rune('a'+i))+".txt"), "x")
	}
	q := pathQuery(r.outside)
	q.Set("limit", "2")
	q.Set("offset", "2")
	rec := apiGet(t, r.s, apiPathFiles, q)
	list := dataAs[agentapi.FileList](t, envelopeOf(t, rec))
	if list.Offset != 2 || list.Total != 5 || !list.HasMore || len(list.Items) != 2 {
		t.Fatalf("page = %+v", list)
	}
	if list.Items[0].Name != "c.txt" || list.Items[1].Name != "d.txt" {
		t.Fatalf("page names = %v", list.Items)
	}
}
