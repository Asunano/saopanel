package trash

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func storeAt(t *testing.T, now func() time.Time) *Store {
	t.Helper()
	return New(Options{Root: filepath.Join(t.TempDir(), "trash"), Keep: time.Hour, Now: now})
}

func TestWriteListGetRemove(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := storeAt(t, func() time.Time { return now })
	id, err := s.NewID()
	if err != nil {
		t.Fatal(err)
	}
	payload := s.Payload(id)
	if err := os.MkdirAll(filepath.Dir(payload), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Entry{ID: id, OriginalPath: "/srv/www/app.txt", Size: 4, Actor: "admin"}
	if err := s.WriteMeta(e); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExpiresAt != now.Add(time.Hour) {
		t.Fatalf("ExpiresAt = %v, want %v", got.ExpiresAt, now.Add(time.Hour))
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("List = %+v err=%v", list, err)
	}
	if err := s.RemoveEntry(id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.EntryDir(id)); !os.IsNotExist(err) {
		t.Fatalf("entry dir still exists: %v", err)
	}
	if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after remove err = %v, want ErrNotFound", err)
	}
}

func TestPurgeExpired(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := storeAt(t, func() time.Time { return now })
	mk := func(deleted time.Time) string {
		id, err := s.NewID()
		if err != nil {
			t.Fatal(err)
		}
		e := Entry{ID: id, OriginalPath: "/tmp/" + id, DeletedAt: deleted}
		if err := s.WriteMeta(e); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := mk(now.Add(-2 * time.Hour))
	fresh := mk(now.Add(-10 * time.Minute))
	n, err := s.PurgeExpired()
	if err != nil || n != 1 {
		t.Fatalf("PurgeExpired = %d, %v; want 1", n, err)
	}
	if _, err := s.Get(old); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old entry still present: %v", err)
	}
	if _, err := s.Get(fresh); err != nil {
		t.Fatalf("fresh entry removed: %v", err)
	}
}

func TestFingerprintFileAndDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("abc"), 0o640); err != nil {
		t.Fatal(err)
	}
	sum, size, isDir, err := Fingerprint(file)
	if err != nil || isDir || size != 3 || sum == "" {
		t.Fatalf("file fingerprint = %q,%d,%v,%v", sum, size, isDir, err)
	}
	sum2, size2, isDir2, err := Fingerprint(dir)
	if err != nil || !isDir2 || size2 != 3 || sum2 == "" || sum2 == sum {
		t.Fatalf("dir fingerprint = %q,%d,%v,%v", sum2, size2, isDir2, err)
	}
}

func TestInvalidIDDoesNotEscapeRoot(t *testing.T) {
	s := storeAt(t, time.Now)
	if _, err := s.Get("../meta"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get traversal err = %v, want ErrNotFound", err)
	}
	if err := s.RemoveEntry("../../etc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RemoveEntry traversal err = %v, want ErrNotFound", err)
	}
}
