package panelkey

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/approvaltoken"
)

func mustLoad(t *testing.T, root string) *Key {
	t.Helper()
	k, err := LoadOrCreate(root)
	if err != nil {
		t.Fatalf("LoadOrCreate(%q): %v", root, err)
	}
	return k
}

func readB64(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return decoded
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return fi.Mode().Perm()
}

// sticky reports the bit FileMode.Perm() hides. The agent directory is 1770,
// and a mode assertion that only looks at Perm() cannot tell 1770 from 0770.
func sticky(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return fi.Mode()&os.ModeSticky != 0
}

func TestLoadOrCreateCreatesKeypair(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)

	if len(k.Private) != ed25519.PrivateKeySize {
		t.Fatalf("private key is %d bytes, want %d", len(k.Private), ed25519.PrivateKeySize)
	}
	if len(k.Public) != ed25519.PublicKeySize {
		t.Fatalf("public key is %d bytes, want %d", len(k.Public), ed25519.PublicKeySize)
	}
	if !bytes.Equal(k.Private.Public().(ed25519.PublicKey), k.Public) {
		t.Fatal("Public is not the public half of Private")
	}
	if k.Kid() == "" || !strings.HasPrefix(k.Kid(), "pk-") {
		t.Fatalf("Kid() = %q, want a pk- fingerprint", k.Kid())
	}
	if k.PrivatePath != filepath.Join(root, "state", "secrets", "panel_ed25519.key") {
		t.Fatalf("PrivatePath = %q", k.PrivatePath)
	}
	if k.PublicPath != filepath.Join(root, "etc", "agent", "panel_ed25519.pub") {
		t.Fatalf("PublicPath = %q", k.PublicPath)
	}

	if got := readB64(t, k.PrivatePath); len(got) != ed25519.SeedSize {
		t.Fatalf("private file holds %d bytes, want the %d-byte seed", len(got), ed25519.SeedSize)
	}
	if got := readB64(t, k.PublicPath); !bytes.Equal(got, k.Public) {
		t.Fatalf("public file = %x, want the loaded public key", got)
	}
	if got := modeOf(t, k.PrivatePath); got != 0o600 {
		t.Fatalf("private mode = %o, want 600", got)
	}
	if got := modeOf(t, k.PublicPath); got != 0o644 {
		t.Fatalf("public mode = %o, want 644", got)
	}
	for name, want := range map[string]os.FileMode{
		filepath.Join(root, "state", "secrets"): 0o700,
		filepath.Join(root, "etc", "agent"):     0o770,
	} {
		if got := modeOf(t, name); got != want {
			t.Fatalf("%s mode = %o, want %o", name, got, want)
		}
	}
	// The fallback matches the installer's 1770: the panel may publish its key
	// there, not rename the agent's config and token next to it.
	if !sticky(t, filepath.Join(root, "etc", "agent")) {
		t.Fatal("etc/agent has no sticky bit, want 1770")
	}
	for _, dir := range []string{filepath.Dir(k.PrivatePath), filepath.Dir(k.PublicPath)} {
		if leftovers, err := filepath.Glob(filepath.Join(dir, "*.tmp")); err != nil {
			t.Fatalf("glob: %v", err)
		} else if len(leftovers) > 0 {
			t.Fatalf("staging files left behind: %v", leftovers)
		}
	}
}

func TestLoadOrCreateIsIdempotent(t *testing.T) {
	root := t.TempDir()
	first := mustLoad(t, root)
	privBefore, err := os.ReadFile(first.PrivatePath)
	if err != nil {
		t.Fatalf("read private: %v", err)
	}
	pubBefore, err := os.ReadFile(first.PublicPath)
	if err != nil {
		t.Fatalf("read public: %v", err)
	}

	second := mustLoad(t, root)
	if !bytes.Equal(first.Private, second.Private) || !bytes.Equal(first.Public, second.Public) {
		t.Fatal("second LoadOrCreate generated a different keypair")
	}
	if first.Kid() != second.Kid() {
		t.Fatalf("kid changed: %q then %q", first.Kid(), second.Kid())
	}
	privAfter, err := os.ReadFile(second.PrivatePath)
	if err != nil {
		t.Fatalf("read private: %v", err)
	}
	pubAfter, err := os.ReadFile(second.PublicPath)
	if err != nil {
		t.Fatalf("read public: %v", err)
	}
	if !bytes.Equal(privBefore, privAfter) || !bytes.Equal(pubBefore, pubAfter) {
		t.Fatal("key files were rewritten on reload")
	}
}

func TestLoadOrCreateAcceptsFullPrivateKey(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)
	full := []byte(base64.StdEncoding.EncodeToString(k.Private))

	if err := os.WriteFile(k.PrivatePath, full, 0o600); err != nil {
		t.Fatalf("write full key: %v", err)
	}
	again := mustLoad(t, root)
	if !bytes.Equal(again.Private, k.Private) || !bytes.Equal(again.Public, k.Public) || again.Kid() != k.Kid() {
		t.Fatal("a 64-byte private key did not load as the same keypair")
	}
}

func TestLoadOrCreateRebuildsMissingPublicFile(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)
	if err := os.Remove(k.PublicPath); err != nil {
		t.Fatalf("remove public: %v", err)
	}

	again := mustLoad(t, root)
	if !bytes.Equal(again.Public, k.Public) {
		t.Fatal("public key changed when rebuilding the missing public file")
	}
	if got := readB64(t, again.PublicPath); !bytes.Equal(got, k.Public) {
		t.Fatalf("rebuilt public file = %x, want %x", got, k.Public)
	}
	if got := modeOf(t, again.PublicPath); got != 0o644 {
		t.Fatalf("rebuilt public mode = %o, want 644", got)
	}
}

func TestLoadOrCreateSignsVerifiableTokens(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)
	now := time.Unix(1_800_000_000, 0)
	want := approvaltoken.Claims{
		Issuer:     "panel",
		Audience:   "agent:node-1",
		ClientID:   "local",
		ApprovalID: "a_1",
		Tool:       "files.write",
		ArgsHash:   approvaltoken.ArgsHash("PUT", "/v1/files/content", []byte(`{}`)),
		NodeID:     "node-1",
		Actor:      "admin",
		Risk:       "write",
		IssuedAt:   now.Unix(),
		ExpiresAt:  now.Add(5 * time.Minute).Unix(),
		JTI:        "0123456789abcdef0123456789abcdef",
	}

	token, err := k.Sign(want)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	got, err := approvaltoken.ParseVerify(k.PublicKey(), token, now)
	if err != nil {
		t.Fatalf("ParseVerify: %v", err)
	}
	if got != want {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}

	head, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	if err != nil {
		t.Fatalf("header: %v", err)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(head, &hdr); err != nil {
		t.Fatalf("header: %v", err)
	}
	if hdr.Alg != "EdDSA" || hdr.Kid != k.Kid() {
		t.Fatalf("header = %+v, want alg=EdDSA kid=%q", hdr, k.Kid())
	}
}

func TestLoadOrCreateRejectsBadPrivateFiles(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"not base64": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("not*base64!"), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
		},
		"wrong size": func(t *testing.T, path string) {
			raw := base64.StdEncoding.EncodeToString(make([]byte, 10))
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
		},
		"inconsistent full key": func(t *testing.T, path string) {
			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			corrupt := append([]byte(nil), priv...)
			corrupt[len(corrupt)-1] ^= 0xff
			raw := base64.StdEncoding.EncodeToString(corrupt)
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
		},
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "state", "secrets", "panel_ed25519.key")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			write(t, path)
			if _, err := LoadOrCreate(root); err == nil {
				t.Fatal("LoadOrCreate accepted a corrupt private key")
			}
		})
	}
}

func TestLoadOrCreateRejectsMismatchedPublicFile(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)

	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate other: %v", err)
	}
	raw := base64.StdEncoding.EncodeToString(otherPub)
	if err := os.WriteFile(k.PublicPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("write public: %v", err)
	}
	if _, err := LoadOrCreate(root); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("error = %v, want a mismatch error", err)
	}
}

func TestLoadOrCreateRefusesPublicKeyWithoutPrivateKey(t *testing.T) {
	root := t.TempDir()
	pubPath := filepath.Join(root, "etc", "agent", "panel_ed25519.pub")
	if err := os.MkdirAll(filepath.Dir(pubPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := os.WriteFile(pubPath, []byte(base64.StdEncoding.EncodeToString(pub)), 0o644); err != nil {
		t.Fatalf("write public: %v", err)
	}

	if _, err := LoadOrCreate(root); err == nil {
		t.Fatal("LoadOrCreate replaced a trusted public key instead of failing")
	}
	privPath := filepath.Join(root, "state", "secrets", "panel_ed25519.key")
	if _, err := os.Stat(privPath); !os.IsNotExist(err) {
		t.Fatalf("private key was created for a public-only tree: %v", err)
	}
}

func TestLoadOrCreateRejectsCorruptPublicFile(t *testing.T) {
	root := t.TempDir()
	k := mustLoad(t, root)
	bad := base64.StdEncoding.EncodeToString(make([]byte, 31))
	if err := os.WriteFile(k.PublicPath, []byte(bad), 0o644); err != nil {
		t.Fatalf("write public: %v", err)
	}
	if _, err := LoadOrCreate(root); err == nil {
		t.Fatal("LoadOrCreate accepted a 31-byte public key")
	}
}

func TestNilKeyMethodsAreSafe(t *testing.T) {
	var k *Key
	if k.PublicKey() != nil || k.Kid() != "" {
		t.Fatal("nil Key returned key material")
	}
	if _, err := k.Sign(approvaltoken.Claims{}); err == nil {
		t.Fatal("nil Key signed a token")
	}
}
