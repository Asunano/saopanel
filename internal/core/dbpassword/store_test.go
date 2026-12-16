package dbpassword

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) (*Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "secrets", "database-passwords.key")
	data := filepath.Join(dir, "secrets", "database-passwords.json")
	store, err := Open(key, data)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return store, key, data
}

// TestStoreRoundTripAndModes: the password survives an atomic rewrite, and both
// files are credential-mode.
func TestStoreRoundTripAndModes(t *testing.T) {
	store, key, data := openTestStore(t)
	if err := store.Put("db", "app", "%", "very-s3cret", "user.create"); err != nil {
		t.Fatalf("put: %v", err)
	}
	got, found, err := store.Get("db", "app", "%")
	if err != nil || !found || got.Password != "very-s3cret" || got.Source != "user.create" {
		t.Fatalf("get = %+v found=%v err=%v", got, found, err)
	}
	for path, want := range map[string]os.FileMode{key: 0o600, data: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode = %o, want %o", path, info.Mode().Perm(), want)
		}
	}
	if _, found, _ := store.Get("db", "app", ""); found {
		t.Fatal("a different host matched the same account")
	}
}

// TestStoreMissingPasswordIsNotAnError: an external account has no entry, which
// the API answers as "not saved", not as a failed read.
func TestStoreMissingPasswordIsNotAnError(t *testing.T) {
	store, _, _ := openTestStore(t)
	_, found, err := store.Get("db", "legacy", "")
	if err != nil || found {
		t.Fatalf("found=%v err=%v, want false/nil", found, err)
	}
}

// TestStoreKeyMissingRefusesToRewrite: a store with ciphertext and no key must
// not generate a new key, or every saved password would be lost.
func TestStoreKeyMissingRefusesToRewrite(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "secrets", "database-passwords.key")
	data := filepath.Join(dir, "secrets", "database-passwords.json")
	store, err := Open(key, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put("db", "app", "", "s3cret", "user.create"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(key, data); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("open without key = %v, want ErrKeyMissing", err)
	}
	if _, err := os.Stat(key); err == nil {
		t.Fatal("a replacement key was written")
	}
}

// TestStoreAADBindsAccount: a blob moved to another entry cannot be opened.
func TestStoreAADBindsAccount(t *testing.T) {
	store, _, data := openTestStore(t)
	if err := store.Put("db", "app", "", "s3cret", "user.create"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	// Swap the account names in the JSON without re-encrypting; GCM's AAD must
	// refuse the moved entry.
	moved := string(raw)
	moved = replaceOnce(moved, `"user":"app"`, `"user":"other"`)
	if moved == string(raw) {
		t.Fatal("fixture did not contain the account")
	}
	if err := os.WriteFile(data, []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Join(filepath.Dir(filepath.Dir(data)), "secrets", "database-passwords.key"), data)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reopened.Get("db", "other", ""); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("moved blob err=%v, want ErrKeyMismatch", err)
	}
}

func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}
