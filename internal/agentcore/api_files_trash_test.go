package agentcore

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
)

func deleteURL(path, confirm string) string {
	q := url.Values{"path": {path}}
	if confirm != "" {
		q.Set("confirm", confirm)
	}
	return apiPathFiles + "?" + q.Encode()
}

func deleteToTrash(t *testing.T, fx *fileFixture, path string) agentapi.FileDeleteResult {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodDelete, deleteURL(path, filepath.Base(path)), apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete %s: status = %d (%s)", path, rec.Code, rec.Body)
	}
	return dataAs[agentapi.FileDeleteResult](t, envelopeOf(t, rec))
}

func trashList(t *testing.T, fx *fileFixture) agentapi.FileTrashList {
	t.Helper()
	rec := apiGet(t, fx.s, apiPathFilesTrash, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("trash list: status = %d (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.FileTrashList](t, envelopeOf(t, rec))
}

func TestFileDeleteTrashRestoreLifecycle(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "trash-me.txt")
	putNewFile(t, fx, target, "keep me")

	rec := apiWriteBody(t, fx.s, http.MethodDelete, deleteURL(target, "wrong"), apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "confirm_required")
	rec = apiWriteBody(t, fx.s, http.MethodDelete, deleteURL(target, ""), apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "confirm_required")

	deleted := deleteToTrash(t, fx, target)
	if deleted.TrashID == "" || deleted.OriginalPath != target || deleted.Dir {
		t.Fatalf("delete result = %+v", deleted)
	}
	if deleted.SHA256 != fileSHA("keep me") || deleted.Bytes != 7 || deleted.ExpiresAt.IsZero() {
		t.Fatalf("delete fingerprint = %+v", deleted)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("delete left the file at %s: %v", target, err)
	}
	entryDir := filepath.Join(fx.root, "state", "trash", "entries", deleted.TrashID)
	for _, name := range []string{"meta.json", "payload"} {
		if _, err := os.Lstat(filepath.Join(entryDir, name)); err != nil {
			t.Fatalf("trash entry is missing %s: %v", name, err)
		}
	}

	list := trashList(t, fx)
	if len(list.Entries) != 1 || list.Entries[0].ID != deleted.TrashID {
		t.Fatalf("trash list = %+v", list)
	}
	if list.KeepDays != 7 || list.Root != filepath.Join(fx.root, "state", "trash") {
		t.Fatalf("trash metadata = %+v", list)
	}

	rec = apiWriteJSON(t, fx.s, apiPathFilesTrashRestore, agentapi.FileTrashRestoreRequest{ID: deleted.TrashID})
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: status = %d (%s)", rec.Code, rec.Body)
	}
	restored := dataAs[agentapi.FileTrashRestoreResult](t, envelopeOf(t, rec))
	if restored.Path != target || restored.TrashID != deleted.TrashID || restored.SnapshotID == "" {
		t.Fatalf("restore result = %+v", restored)
	}
	if body, _ := os.ReadFile(target); string(body) != "keep me" {
		t.Fatalf("restored content = %q", body)
	}
	if list := trashList(t, fx); len(list.Entries) != 0 || list.Entries == nil {
		t.Fatalf("trash after restore = %+v", list)
	}
}

func TestFileTrashRestoreConflict(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "conflict.txt")
	putNewFile(t, fx, target, "first")
	deleted := deleteToTrash(t, fx, target)
	putNewFile(t, fx, target, "second")

	rec := apiWriteJSON(t, fx.s, apiPathFilesTrashRestore, agentapi.FileTrashRestoreRequest{ID: deleted.TrashID})
	wantAPIError(t, rec, http.StatusConflict, "dest_exists")
	if body, _ := os.ReadFile(target); string(body) != "second" {
		t.Fatalf("failed restore overwrote the target: %q", body)
	}
	if list := trashList(t, fx); len(list.Entries) != 1 {
		t.Fatalf("trash entry disappeared after a refused restore: %+v", list)
	}

	// The conflict is a precondition, not a lost entry: removing the target
	// lets the same id restore.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	rec = apiWriteJSON(t, fx.s, apiPathFilesTrashRestore, agentapi.FileTrashRestoreRequest{ID: deleted.TrashID})
	if rec.Code != http.StatusOK {
		t.Fatalf("restore after cleanup: status = %d (%s)", rec.Code, rec.Body)
	}
	if body, _ := os.ReadFile(target); string(body) != "first" {
		t.Fatalf("restored content = %q", body)
	}
}

func TestFileTrashPurge(t *testing.T) {
	fx := newFileFixture(t)
	first := filepath.Join(fx.root, "www", "purge-a.txt")
	second := filepath.Join(fx.root, "www", "purge-b.txt")
	putNewFile(t, fx, first, "a")
	putNewFile(t, fx, second, "b")
	a := deleteToTrash(t, fx, first)
	_ = deleteToTrash(t, fx, second)

	rec := apiWriteJSON(t, fx.s, apiPathFilesTrashPurge, agentapi.FileTrashPurgeRequest{ID: a.TrashID})
	if rec.Code != http.StatusOK {
		t.Fatalf("purge one: status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.FileTrashPurgeResult](t, envelopeOf(t, rec))
	if !out.Purged || out.Removed != 1 {
		t.Fatalf("purge one result = %+v", out)
	}
	if list := trashList(t, fx); len(list.Entries) != 1 {
		t.Fatalf("trash after single purge = %+v", list)
	}

	rec = apiWriteJSON(t, fx.s, apiPathFilesTrashPurge, agentapi.FileTrashPurgeRequest{ID: "deadbeef"})
	wantAPIError(t, rec, http.StatusNotFound, "trash_not_found")

	rec = apiWriteJSON(t, fx.s, apiPathFilesTrashPurge, agentapi.FileTrashPurgeRequest{})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear trash: status = %d (%s)", rec.Code, rec.Body)
	}
	out = dataAs[agentapi.FileTrashPurgeResult](t, envelopeOf(t, rec))
	if !out.Purged || out.Removed != 1 {
		t.Fatalf("clear result = %+v", out)
	}
	if list := trashList(t, fx); len(list.Entries) != 0 {
		t.Fatalf("trash after clear = %+v", list)
	}
}

func TestFileDeletePolicyDenied(t *testing.T) {
	fx := newFileFixture(t)
	dot := filepath.Join(fx.root, "www", ".ssh", "id")
	rec := apiWriteBody(t, fx.s, http.MethodDelete, deleteURL(dot, "id"), apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")

	rec = apiWriteBody(t, fx.s, http.MethodDelete, deleteURL("/etc/hosts", "hosts"), apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")
}

func TestFileDeleteMissingPath(t *testing.T) {
	fx := newFileFixture(t)
	missing := filepath.Join(fx.root, "www", "already-gone.txt")
	rec := apiWriteBody(t, fx.s, http.MethodDelete, deleteURL(missing, "already-gone.txt"), apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, "path_not_found")
}

func TestFileTrashDirectoryRoundTrip(t *testing.T) {
	fx := newFileFixture(t)
	dir := filepath.Join(fx.root, "www", "tree")
	writeFixture(t, filepath.Join(dir, "a.txt"), "one", 0o644)

	deleted := deleteToTrash(t, fx, dir)
	if !deleted.Dir || deleted.Bytes != 3 {
		t.Fatalf("directory delete = %+v", deleted)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("directory still exists after delete: %v", err)
	}
	rec := apiWriteJSON(t, fx.s, apiPathFilesTrashRestore, agentapi.FileTrashRestoreRequest{ID: deleted.TrashID})
	if rec.Code != http.StatusOK {
		t.Fatalf("directory restore: status = %d (%s)", rec.Code, rec.Body)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(body) != "one" {
		t.Fatalf("restored directory content = %q, %v", body, err)
	}
}
