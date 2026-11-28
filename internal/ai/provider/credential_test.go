package provider

// Guard rails around the one credential write in the panel (08 §6 ① as
// amended): internal/ai/provider is exempt from lint-arch rule 12 because a
// master key is not a user file, and the exemption is only honest while the
// write stays in one function with one set of guarantees.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

// TestMasterKeyIsNotOverwritten: a second key must never replace a live one.
// Overwriting would orphan every ciphertext in the database with no warning
// until the first decrypt fails.
func TestMasterKeyIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ai", "master.key")
	first, err := MasterKey(path)
	if err != nil {
		t.Fatalf("MasterKey: %v", err)
	}
	if _, err := createMasterKey(path); err == nil {
		t.Fatal("createMasterKey overwrote an existing key")
	}
	ResetKeyCache()
	again, err := MasterKey(path)
	if err != nil {
		t.Fatalf("MasterKey after a refused overwrite: %v", err)
	}
	if string(first) != string(again) {
		t.Fatal("the key changed under a refused overwrite")
	}
}

// TestMasterKeyRefusesSymlink: ai/master.key -> /etc/shadow would otherwise be
// written through.
func TestMasterKeyRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ai"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("do not touch"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	link := filepath.Join(dir, "ai", "master.key")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported here: %v", err)
	}
	if _, err := createMasterKey(link); err == nil {
		t.Fatal("createMasterKey followed a symlink")
	}
	body, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(body) != "do not touch" {
		t.Fatal("the symlink target was overwritten")
	}
}

// TestCredentialWriteLivesInOneFile is the enforced part of the exemption: one
// os.OpenFile/os.WriteFile in the whole package, and it is in crypto.go.
func TestCredentialWriteLivesInOneFile(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	total := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		n := strings.Count(string(body), "os.OpenFile(") + strings.Count(string(body), "os.WriteFile(")
		if n > 0 && name != "crypto.go" {
			t.Fatalf("credential write moved to %s: keep it in crypto.go", name)
		}
		total += n
	}
	if total != 1 {
		t.Fatalf("found %d credential writes, want exactly 1 (createMasterKey)", total)
	}
}

// TestMissingKeyWithStoredCiphertextFails: a restored database whose key file
// is gone must not quietly mint a new key — that would orphan every stored
// credential. The panel reports the assistant unavailable instead.
func TestMissingKeyWithStoredCiphertextFails(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.Save(context.Background(), sample()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.Remove(filepath.Join(h.dataDir, "ai", "master.key")); err != nil {
		t.Fatalf("remove key: %v", err)
	}
	ResetKeyCache()
	db, err := store.Open(context.Background(), h.dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db.Close()
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	defer w.Close()

	_, err = New(Options{DB: db.SQL(), Writer: w, KeyPath: filepath.Join(h.dataDir, "ai", "master.key")})
	if !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("err = %v, want ErrKeyMissing", err)
	}
	if _, statErr := os.Stat(filepath.Join(h.dataDir, "ai", "master.key")); !os.IsNotExist(statErr) {
		t.Fatal("a new key was written even though ciphertexts exist")
	}
}
