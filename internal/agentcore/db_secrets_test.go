package agentcore

// P4d-2 tests for the database DSN store. They exercise the real filesystem: the
// guarantees are modes, an atomic replace and a reference a registry row can
// validate, none of which a mock would prove.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const databaseTestDSN = "postgres://saopanel:TOPSECRET@127.0.0.1:5432/app"

// newDatabaseSecretStoreFixture returns a store rooted in a fresh temporary
// tree and the absolute path of the directory it owns.
func newDatabaseSecretStoreFixture(t *testing.T) (*databaseSecrets, string) {
	t.Helper()
	root := t.TempDir()
	return newDatabaseSecrets(root), filepath.Join(root, "state", "secrets", "databases")
}

func TestDatabaseSecretsWrite(t *testing.T) {
	st, dir := newDatabaseSecretStoreFixture(t)
	ref, err := st.Write("pg-main", databaseTestDSN)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if ref != "state/secrets/databases/pg-main.dsn" {
		t.Fatalf("ref = %q", ref)
	}
	if !st.Has("pg-main") {
		t.Fatal("Has is false after Write")
	}
	base := filepath.Base(dir)
	if base != "databases" {
		t.Fatalf("store dir = %q", dir)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("dir mode = %o, want 700", got)
	}
	file := filepath.Join(dir, "pg-main.dsn")
	info, err = os.Stat(file)
	if err != nil {
		t.Fatalf("stat secret: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("file mode = %o, want 600", got)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read secret: %v", err)
	}
	if string(content) != databaseTestDSN {
		t.Fatalf("secret content = %q", content)
	}
	assertOnlySecretFiles(t, dir, "pg-main.dsn")
}

// TestDatabaseSecretsWriteReplacesAtomically checks the second write: the old
// value is gone, the mode is restored on a loosened directory and no temporary
// file survives the rename.
func TestDatabaseSecretsWriteReplacesAtomically(t *testing.T) {
	st, dir := newDatabaseSecretStoreFixture(t)
	if _, err := st.Write("pg-main", "old-dsn"); err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("loosen dir: %v", err)
	}
	ref, err := st.Write("pg-main", databaseTestDSN)
	if err != nil {
		t.Fatalf("second Write: %v", err)
	}
	if ref != "state/secrets/databases/pg-main.dsn" {
		t.Fatalf("ref = %q", ref)
	}
	content, err := os.ReadFile(filepath.Join(dir, "pg-main.dsn"))
	if err != nil {
		t.Fatalf("read secret: %v", err)
	}
	if string(content) != databaseTestDSN {
		t.Fatalf("secret was not replaced whole: %q", content)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode after replace = %v, %v", info, err)
	}
	assertOnlySecretFiles(t, dir, "pg-main.dsn")
}

func TestDatabaseSecretsRemoveAndHas(t *testing.T) {
	st, dir := newDatabaseSecretStoreFixture(t)
	if st.Has("missing") {
		t.Fatal("Has is true before Write")
	}
	if err := st.Remove("missing"); err != nil {
		t.Fatalf("Remove of a missing secret: %v", err)
	}
	if _, err := st.Write("gone", databaseTestDSN); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := st.Remove("gone"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if st.Has("gone") {
		t.Fatal("Has is true after Remove")
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.dsn")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("secret file survived Remove: %v", err)
	}
	// A repeated remove is still success, which is what a delete retry needs.
	if err := st.Remove("gone"); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
}

func TestDatabaseSecretsRejectsBadID(t *testing.T) {
	st, dir := newDatabaseSecretStoreFixture(t)
	for _, id := range []string{"", ".", "..", "../escape", "a/b", `a\b`,
		"a\x00b", "a b", strings.Repeat("a", 65)} {
		if _, err := st.Write(id, databaseTestDSN); !errors.Is(err, databaseSecretErrID) {
			t.Fatalf("Write(%q) err = %v, want the id error", id, err)
		}
		if st.Has(id) {
			t.Fatalf("Has(%q) is true", id)
		}
		if err := st.Remove(id); err != nil && !errors.Is(err, databaseSecretErrID) {
			t.Fatalf("Remove(%q) err = %v", id, err)
		}
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("a bad id wrote something: %v", entries)
	}
}

func TestDatabaseSecretsRejectsBadDSN(t *testing.T) {
	st, _ := newDatabaseSecretStoreFixture(t)
	for _, dsn := range []string{"", "   ", "line\x00break", strings.Repeat("x", 4097)} {
		_, err := st.Write("pg-main", dsn)
		if !errors.Is(err, databaseSecretErrDSN) {
			t.Fatalf("Write with a bad DSN err = %v", err)
		}
		if st.Has("pg-main") {
			t.Fatal("a bad DSN was stored")
		}
	}
	if _, err := st.Write("pg-main", databaseTestDSN); err != nil {
		t.Fatalf("Write after refusals: %v", err)
	}
}

// TestDatabaseSecretsErrorNeverCarriesDSN pins the one leak this layer can
// still cause: a wrapped filesystem error that repeats the value it wrote.
func TestDatabaseSecretsErrorNeverCarriesDSN(t *testing.T) {
	for _, st := range []*databaseSecrets{nil, {}} {
		if st != nil {
			st.dir = ""
		}
		_, err := st.Write("pg-main", databaseTestDSN)
		if err == nil {
			t.Fatal("Write on an unwired store succeeded")
		}
		if strings.Contains(err.Error(), "TOPSECRET") {
			t.Fatalf("error leaks the DSN: %v", err)
		}
	}
}

// TestDatabaseSecretsWriteFailureLeavesNoTemp makes the final name a directory,
// so the rename fails after the temp file was written.
func TestDatabaseSecretsWriteFailureLeavesNoTemp(t *testing.T) {
	st, dir := newDatabaseSecretStoreFixture(t)
	final := filepath.Join(dir, "taken.dsn")
	if err := os.MkdirAll(final, 0o700); err != nil {
		t.Fatalf("plant directory: %v", err)
	}
	if _, err := st.Write("taken", databaseTestDSN); err == nil {
		t.Fatal("Write replaced a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "taken.dsn" {
		t.Fatalf("temporary file survived the failure: %v", entries)
	}
}

// assertOnlySecretFiles pins that a write leaves exactly the expected entries:
// no temp file and no sidecar.
func assertOnlySecretFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != len(want) {
		t.Fatalf("dir entries = %v, want %v", entries, want)
	}
	for i, name := range want {
		if entries[i].Name() != name {
			t.Fatalf("dir entries = %v, want %v", entries, want)
		}
	}
}
