package file

import (
	"errors"
	"io/fs"
	"testing"
)

type failingDirEntry struct{}

func (failingDirEntry) Name() string      { return "gone.txt" }
func (failingDirEntry) IsDir() bool       { return false }
func (failingDirEntry) Type() fs.FileMode { return 0 }
func (failingDirEntry) Info() (fs.FileInfo, error) {
	return nil, errors.New("disappeared during walk")
}

// An entry that disappears between WalkDir and Info must still produce a hit
// without stat fields, not a nil-pointer panic that fails the whole search.
func TestSearchHitSurvivesVanishedEntry(t *testing.T) {
	got := searchHit("/tmp/gone.txt", failingDirEntry{})
	if got.Name != "gone.txt" || got.Path != "/tmp/gone.txt" || got.Dir {
		t.Fatalf("searchHit = %+v", got)
	}
	if got.Size != 0 || got.Mode != "" || got.Perm != "" {
		t.Fatalf("vanished entry invented stat data: %+v", got)
	}
}
