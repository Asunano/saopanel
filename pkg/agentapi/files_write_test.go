package agentapi

import (
	"encoding/json"
	"testing"
	"time"
)

// Write-side DTO tags are the wire contract: a rename is a breaking change
// even though the types carry no behaviour.

func TestFileWriteResultGolden(t *testing.T) {
	raw, err := json.Marshal(FileWriteResult{
		Path: "/opt/saopanel/www/index.html", SHA256: "abc123", Bytes: 12,
		ETag: `"file:abc123"`, SnapshotID: "s01",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"path":"/opt/saopanel/www/index.html","sha256":"abc123","bytes":12,` +
		`"etag":"\"file:abc123\"","snapshot_id":"s01"}`
	if string(raw) != want {
		t.Fatalf("file write result drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestFileDeleteResultGolden(t *testing.T) {
	at := time.Date(2026, 12, 11, 2, 54, 44, 0, time.UTC)
	raw, err := json.Marshal(FileDeleteResult{
		TrashID: "t1", OriginalPath: "/opt/saopanel/www/a.txt", ExpiresAt: at,
		SnapshotID: "s01", Bytes: 3, SHA256: "abc", Dir: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"trash_id":"t1","original_path":"/opt/saopanel/www/a.txt",` +
		`"expires_at":"2026-12-11T02:54:44Z","snapshot_id":"s01","bytes":3,` +
		`"sha256":"abc","dir":false}`
	if string(raw) != want {
		t.Fatalf("file delete result drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestFileTrashListEmptyEntriesAreArray(t *testing.T) {
	raw, err := json.Marshal(FileTrashList{Entries: []FileTrashEntry{}, KeepDays: 7, Root: "/opt/saopanel/state/trash"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"entries":[],"keep_days":7,"root":"/opt/saopanel/state/trash"}`
	if string(raw) != want {
		t.Fatalf("trash list drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestFileTrashPurgeGolden(t *testing.T) {
	raw, err := json.Marshal(FileTrashPurgeResult{Purged: true, Removed: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"purged":true,"removed":2}`
	if string(raw) != want {
		t.Fatalf("trash purge drifted: got %s, want %s", raw, want)
	}
}
