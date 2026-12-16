package agentapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The file/log DTO tags are the contract; a rename is a breaking change even
// though these types carry no behaviour.

func TestFileEntryGolden(t *testing.T) {
	entry := FileEntry{
		Name:    "index.html",
		Path:    "/opt/saopanel/www/blog/index.html",
		Dir:     false,
		Size:    12,
		Mode:    "-rw-r--r--",
		Perm:    "0644",
		ModTime: time.Date(2026, 12, 4, 2, 54, 44, 0, time.UTC),
		ETag:    `"file:` + strings.Repeat("a", 64) + `"`,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"index.html","path":"/opt/saopanel/www/blog/index.html","dir":false,` +
		`"size":12,"mode":"-rw-r--r--","perm":"0644","mod_time":"2026-12-04T02:54:44Z",` +
		`"etag":"\"file:` + strings.Repeat("a", 64) + `\"","uid":0,"gid":0}`
	if string(raw) != want {
		t.Fatalf("file entry drifted:\n got %s\nwant %s", raw, want)
	}
}

// A directory, an oversized file and every list item carry no etag, so the
// field must disappear rather than serialize as "".
func TestFileEntryETagOmitted(t *testing.T) {
	raw, err := json.Marshal(FileEntry{Name: "site", Path: "/srv/site", Dir: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "etag") {
		t.Fatalf("empty etag was serialized: %s", raw)
	}
}

func TestFileRootsGolden(t *testing.T) {
	raw, err := json.Marshal(FileRoots{Roots: []FileRoot{
		{Path: "/opt/saopanel/www", Zone: "managed", Write: false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"roots":[{"path":"/opt/saopanel/www","zone":"managed","write":false}]}`
	if string(raw) != want {
		t.Fatalf("file roots drifted: got %s, want %s", raw, want)
	}
}

func TestFileListEmptyItemsAreArray(t *testing.T) {
	raw, err := json.Marshal(FileList{Path: "/srv", Items: []FileEntry{}, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"path":"/srv","items":[],"limit":200,"offset":0,"total":0,"has_more":false}`
	if string(raw) != want {
		t.Fatalf("file list drifted: got %s, want %s", raw, want)
	}
}
