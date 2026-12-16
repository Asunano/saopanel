package dockerregistry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/store"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	key := filepath.Join(dir, "state", "secrets", "docker-registry.key")
	return New(db.SQL(), key), key
}

func TestRegistrySealOpenAndAAD(t *testing.T) {
	_, keyPath := newTestStore(t)
	c := newCipherKey(keyPath)
	blob, err := c.seal("s3cret", "id-1")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.open(blob, "id-1")
	if err != nil || plain != "s3cret" {
		t.Fatalf("open = %q, %v", plain, err)
	}
	if _, err := c.open(blob, "id-2"); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("AAD switch = %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v", info.Mode().Perm())
	}
	// A missing key must not be recreated by open.
	other := newCipherKey(filepath.Join(t.TempDir(), "none.key"))
	if _, err := other.open(blob, "id-1"); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("missing key open = %v", err)
	}
	if _, err := os.Stat(other.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("open created a key")
	}
}

func TestRegistryCreateListNeverReturnsPassword(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	view, err := s.Put(ctx, "", Input{
		URL: "https://registry.example.com:5000", Name: "team", Username: "deploy",
		Password: "p@ss", Actor: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !view.HasPassword || view.Username != "deploy" || view.URL != "registry.example.com:5000" {
		t.Fatalf("view = %+v", view)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "p@ss") {
		t.Fatalf("list JSON leaked the password: %s", raw)
	}
	if !strings.Contains(string(raw), `"has_password":true`) {
		t.Fatalf("list JSON = %s", raw)
	}
}

func TestRegistryResolveHostPortAndDockerHub(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Put(ctx, "", Input{
		URL: "registry.example.com:5000", Username: "u", Password: "p", Actor: "a",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "docker.io", Input{
		URL: "docker.io", Username: "hub", Password: "hp", Actor: "a",
	}); err != nil {
		t.Fatal(err)
	}
	cred, ok, err := s.Resolve(ctx, "registry.example.com:5000/team/app:1.0")
	if err != nil || !ok || cred.Username != "u" || cred.Password != "p" ||
		cred.Server != "registry.example.com:5000" {
		t.Fatalf("cred = %+v ok=%v err=%v", cred, ok, err)
	}
	cred, ok, err = s.Resolve(ctx, "index.docker.io/library/nginx:latest")
	if err != nil || !ok || cred.Username != "hub" {
		t.Fatalf("hub cred = %+v ok=%v err=%v", cred, ok, err)
	}
	if _, ok, err := s.Resolve(ctx, "quay.io/team/app"); err != nil || ok {
		t.Fatalf("unknown host ok=%v err=%v", ok, err)
	}
}

func TestRegistryBuiltinIsPermanentButHoldsCredential(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	view, err := s.Get(ctx, "docker.io")
	if err != nil || !view.Builtin || view.URL != "docker.io" {
		t.Fatalf("builtin = %+v %v", view, err)
	}
	if err := s.Delete(ctx, "docker.io"); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("delete builtin = %v", err)
	}
	updated, err := s.Put(ctx, "docker.io", Input{
		URL: "hub.example.com", Username: "hub", Password: "secret", Actor: "a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.URL != "docker.io" || !updated.HasPassword {
		t.Fatalf("builtin update = %+v", updated)
	}
}

func TestRegistryUpdateKeepsPasswordWhenBlank(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	view, err := s.Put(ctx, "", Input{URL: "reg.example.com", Username: "u", Password: "p", Actor: "a"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.Put(ctx, view.ID, Input{URL: "reg.example.com", Name: "renamed", Actor: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "renamed" || updated.Username != "u" || !updated.HasPassword {
		t.Fatalf("updated = %+v", updated)
	}
	cred, ok, err := s.Resolve(ctx, "reg.example.com/app")
	if err != nil || !ok || cred.Password != "p" {
		t.Fatalf("cred = %+v ok=%v err=%v", cred, ok, err)
	}
}

func TestRegistryMissingKeyIsReported(t *testing.T) {
	s, keyPath := newTestStore(t)
	ctx := context.Background()
	view, err := s.Put(ctx, "", Input{URL: "reg.example.com", Username: "u", Password: "p", Actor: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	// A restarted panel starts with a cold key cache; the test must not keep
	// using the key it already read.
	s.cipher.key = nil
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list {
		if item.ID == view.ID {
			found = true
			if item.HasPassword || !strings.Contains(item.CredentialError, "docker-registry.key") {
				t.Fatalf("missing-key view = %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("registry missing from list")
	}
	if _, _, err := s.Resolve(ctx, "reg.example.com/app"); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("resolve with missing key = %v", err)
	}
}

func TestRegistryDuplicateAndValidation(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Put(ctx, "", Input{URL: "reg.example.com", Actor: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "", Input{URL: "https://REG.example.com/", Actor: "a"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate = %v", err)
	}
	for _, raw := range []string{
		"", "https://", "reg.example.com/team", "reg.example.com/app?x=1",
		"reg.example.com:0", "user@reg.example.com", "reg example.com",
		"myregistry",
	} {
		if _, _, err := NormalizeURL(raw); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("%q accepted: %v", raw, err)
		}
	}
	if got, insecure, err := NormalizeURL("http://reg.example.com:5000"); err != nil ||
		got != "reg.example.com:5000" || !insecure {
		t.Fatalf("http = %q insecure=%v err=%v", got, insecure, err)
	}
}

// A host without a dot and without a port is a Docker Hub namespace to the
// daemon, so it cannot be a registry of its own.
func TestRegistryRejectsSingleLabelHost(t *testing.T) {
	for _, raw := range []string{"myregistry", "https://myregistry", "MyRegistry"} {
		if _, _, err := NormalizeURL(raw); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("%q accepted: %v", raw, err)
		}
	}
	for _, raw := range []string{"myregistry:5000", "localhost", "localhost:5000", "reg.example.com"} {
		if _, _, err := NormalizeURL(raw); err != nil {
			t.Fatalf("%q refused: %v", raw, err)
		}
	}
	if got := hostOf("myregistry/team/app:1"); got != "myregistry" {
		t.Fatalf("hostOf = %q", got)
	}
}

// An update that keeps the stored password answers the same as List when the
// key file is gone: the page must not read "password saved" for a password
// the panel cannot open.
func TestRegistryUpdateReportsMissingKey(t *testing.T) {
	s, keyPath := newTestStore(t)
	ctx := context.Background()
	view, err := s.Put(ctx, "", Input{URL: "reg.example.com", Username: "u", Password: "p", Actor: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	// A restarted panel opens the same database with a cold key cache.
	dbPath := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(keyPath))), "panel.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cold := New(db.SQL(), keyPath)
	updated, err := cold.Put(ctx, view.ID, Input{URL: "reg.example.com", Name: "renamed", Actor: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.HasPassword || !strings.Contains(updated.CredentialError, "docker-registry.key") {
		t.Fatalf("updated = %+v", updated)
	}
}

// The reference side resolves by Docker's rule; the address side never guesses.
func TestReferenceHostOf(t *testing.T) {
	cases := map[string]string{
		"myuser/app:1.0":                "docker.io",
		"app:1.0":                       "docker.io",
		"alpine:3.20":                   "docker.io",
		"alpine@sha256:abc":             "docker.io",
		"library/nginx:1.27":            "docker.io",
		"myregistry/team/app":           "docker.io",
		"docker.io/myuser/app:1.0":      "docker.io",
		"index.docker.io/library/nginx": "docker.io",
		"registry-1.docker.io/nginx":    "docker.io",
		"ghcr.io/team/app:1.0":          "ghcr.io",
		"localhost:5000/app":            "localhost:5000",
		"localhost/app":                 "localhost",
		"myregistry:5000/team/app":      "myregistry:5000",
		"https://reg.example.com/app":   "reg.example.com",
	}
	for reference, want := range cases {
		if got := ReferenceHostOf(reference); got != want {
			t.Fatalf("ReferenceHostOf(%q) = %q, want %q", reference, got, want)
		}
	}
	for address, want := range map[string]string{
		"myregistry":                "myregistry",
		"myregistry:5000":           "myregistry:5000",
		"docker.io":                 "docker.io",
		"https://index.docker.io":   "docker.io",
		"registry.example.com:5000": "registry.example.com:5000",
	} {
		if got := RegistryHostOf(address); got != want {
			t.Fatalf("RegistryHostOf(%q) = %q, want %q", address, got, want)
		}
	}
	// A single-label row can never match: the reference is a Hub name.
	if ReferenceHostOf("myregistry/team/app") == RegistryHostOf("myregistry") {
		t.Fatal("a single-label row must not match an unqualified reference")
	}
}
