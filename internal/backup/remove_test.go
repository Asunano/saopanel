package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveFilesDeletesFilesAndIgnoresMissing(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.sql")
	second := filepath.Join(dir, "second.sql")
	missing := filepath.Join(dir, "missing.sql")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("dump"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := RemoveFiles(first, missing, second); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists: %v", path, err)
		}
	}
	if err := RemoveFiles(first, missing, second); err != nil {
		t.Fatalf("second cleanup is not idempotent: %v", err)
	}
}

func TestRemoveEmptyDirDeletesEmptyDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "empty")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RemoveEmptyDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty directory still exists: %v", err)
	}
	if err := RemoveEmptyDir(dir); err != nil {
		t.Fatalf("missing directory is not idempotent: %v", err)
	}
}

func TestRemoveEmptyDirKeepsNonEmptyDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "non-empty")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "keep.sql")
	if err := os.WriteFile(file, []byte("dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveEmptyDir(dir); err == nil {
		t.Fatal("RemoveEmptyDir removed a non-empty directory")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("non-empty directory content changed: %v", err)
	}
}

func TestRemoveEmptyDirRejectsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(path, []byte("dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveEmptyDir(path); err == nil {
		t.Fatal("RemoveEmptyDir removed a file")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file was removed: %v", err)
	}
}
