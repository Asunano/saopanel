// Package panelkey owns the panel's approval-signing keypair on disk.
//
// The private seed lives under state/secrets with mode 0600: only the panel
// process reads it, and BFF code mints approval tokens from it without the
// browser ever seeing it. The public half is published to the agent's trust
// directory so the agent can verify what the panel signed. The two paths come
// from internal/paths; this package never hard-codes them.
//
// LoadOrCreate is the only entry point: the first caller generates the pair,
// every later caller reads it back. A key is never silently replaced — a
// mismatched or truncated file is an error, because regenerating it would
// invalidate every token and trust entry already issued.
package panelkey

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"saopanel/internal/paths"
	"saopanel/pkg/approvaltoken"
)

// Permission bits of the two files and their directories. The modes are
// exact, not hopeful: files are chmod-ed before rename, and a directory the
// loader creates is chmod-ed against the process umask.
//
// agentDir is 1770 root:saopanel in the layout (path-model §4): the panel
// enters it to read the agent's api.token and to publish its public key, and
// the sticky bit stops that same grant from renaming or unlinking agent.yaml
// and token, which the panel neither owns nor may write. os.ModeSticky is the
// Go spelling of the sticky bit — 0o1770 alone is masked down to 0770.
// This fallback mode matches the installer; an existing directory is left
// alone, because the panel must not loosen what an operator hardened.
const (
	privateMode = 0o600
	publicMode  = 0o644
	secretDir   = 0o700
	agentDir    = 0o1770 | os.ModeSticky
)

// mu serialises generation: two goroutines asked for the key at the same time
// must not each write a pair and have one silently win.
var mu sync.Mutex

// Key is one loaded keypair.
type Key struct {
	Private     ed25519.PrivateKey
	Public      ed25519.PublicKey
	KID         string
	PrivatePath string
	PublicPath  string
}

// LoadOrCreate returns the keypair under root, generating it on first use.
//
// The private file holds the base64 of the 32-byte seed (a 64-byte full key is
// also read, for callers that wrote ed25519.PrivateKey); the public file holds
// the base64 of the 32-byte public key. Repeated calls are idempotent: the
// existing bytes and the derived kid are reused.
func LoadOrCreate(root string) (*Key, error) {
	mu.Lock()
	defer mu.Unlock()

	l := paths.Under(root)
	k := &Key{PrivatePath: l.PanelPrivateKey(), PublicPath: l.AgentPanelPubKey()}
	if err := prepareDirs(l); err != nil {
		return nil, err
	}

	priv, err := readPrivate(k.PrivatePath)
	if errors.Is(err, fs.ErrNotExist) {
		priv, err = createPrivate(k)
	}
	if err != nil {
		return nil, err
	}
	k.Private = priv
	k.Public = priv.Public().(ed25519.PublicKey)
	if err := syncPublic(k); err != nil {
		return nil, err
	}
	k.KID = fingerprint(k.Public)
	return k, nil
}

// Sign mints one approval token with this key and its kid.
func (k *Key) Sign(c approvaltoken.Claims) (string, error) {
	if k == nil || len(k.Private) != ed25519.PrivateKeySize {
		return "", errors.New("panelkey: no private key loaded")
	}
	return approvaltoken.Sign(k.Private, k.KID, c)
}

// PublicKey is the verification half, for a trust-list entry.
func (k *Key) PublicKey() ed25519.PublicKey {
	if k == nil {
		return nil
	}
	return k.Public
}

// Kid names this key in a trust list. It is derived from the public key, so it
// survives a restart and cannot drift from the material it names.
func (k *Key) Kid() string {
	if k == nil {
		return ""
	}
	return k.KID
}

// prepareDirs creates the state and agent directories with the modes the
// layout documents. Existing directories are left alone: the panel must not
// loosen a directory an operator hardened.
func prepareDirs(l paths.Layout) error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{
		{l.State(), 0o750},
		{filepath.Dir(l.PanelPrivateKey()), secretDir},
		{l.Etc(), 0o755},
		{filepath.Dir(l.AgentPanelPubKey()), agentDir},
	} {
		if err := ensureDir(d.path, d.mode); err != nil {
			return err
		}
	}
	return nil
}

func ensureDir(path string, mode os.FileMode) error {
	fi, err := os.Stat(path)
	if err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("panelkey: %s is not a directory", path)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("panelkey: stat %s: %w", path, err)
	}
	if err := os.MkdirAll(path, mode); err != nil {
		return fmt.Errorf("panelkey: create %s: %w", path, err)
	}
	// MkdirAll applies the umask; the documented modes are exact.
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("panelkey: chmod %s: %w", path, err)
	}
	return nil
}

// createPrivate generates a keypair and writes the private seed.
func createPrivate(k *Key) (ed25519.PrivateKey, error) {
	if _, err := os.Stat(k.PublicPath); err == nil {
		return nil, fmt.Errorf("panelkey: %s exists but %s is missing; refusing to replace a trusted key", k.PublicPath, k.PrivatePath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("panelkey: stat %s: %w", k.PublicPath, err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("panelkey: generate: %w", err)
	}
	if err := writeAtomic(k.PrivatePath, encode(priv.Seed()), privateMode); err != nil {
		return nil, err
	}
	return priv, nil
}

// syncPublic reads the public file and checks it against the private key,
// writing it when it is missing. A public file that does not match is an
// error: the agent would trust a key the panel cannot sign for.
func syncPublic(k *Key) error {
	pub, err := readPublic(k.PublicPath)
	if errors.Is(err, fs.ErrNotExist) {
		return writeAtomic(k.PublicPath, encode(k.Public), publicMode)
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(pub, k.Public) {
		return fmt.Errorf("panelkey: %s does not match %s", k.PublicPath, k.PrivatePath)
	}
	return nil
}

func readPrivate(path string) (ed25519.PrivateKey, error) {
	key, err := readKey(path)
	if err != nil {
		return nil, err
	}
	switch len(key) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(key), nil
	case ed25519.PrivateKeySize:
		full := ed25519.PrivateKey(key)
		if !bytes.Equal(ed25519.NewKeyFromSeed(full.Seed()), full) {
			return nil, fmt.Errorf("panelkey: %s: private key does not match its seed", path)
		}
		return full, nil
	default:
		return nil, fmt.Errorf("panelkey: %s: %d bytes, want %d (seed) or %d (private key)",
			path, len(key), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}

func readPublic(path string) (ed25519.PublicKey, error) {
	key, err := readKey(path)
	if err != nil {
		return nil, err
	}
	if len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("panelkey: %s: %d bytes, want %d", path, len(key), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(key), nil
}

// readKey decodes a base64 key file, tolerating a trailing newline. The
// fs.ErrNotExist is passed through unwrapped so callers can branch on it.
func readKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(raw)))
	if err != nil {
		return nil, fmt.Errorf("panelkey: %s: not base64: %w", path, err)
	}
	return decoded, nil
}

// writeAtomic writes data with mode in one rename, so a reader never sees a
// half-written key and a crash leaves either the old file or the new one.
//
// The staging name is fixed rather than random: a leftover from a crash is
// truncated by the next attempt, and the rename consumes it. Creating and
// removing a temp file would be a second mutation door, which lint-arch keeps
// shut outside the safety pipeline.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, privateMode)
	if err != nil {
		return fmt.Errorf("panelkey: create %s: %w", tmp, err)
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return fmt.Errorf("panelkey: chmod %s: %w", tmp, err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("panelkey: write %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("panelkey: sync %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("panelkey: close %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("panelkey: rename %s: %w", path, err)
	}
	return nil
}

func encode(raw []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(raw))
}

// fingerprint is the kid: the first 8 bytes of SHA-256 over the raw public key,
// hex encoded with a "pk-" prefix. 64 bits is far beyond the number of keys a
// node will ever trust, and the full key is what actually verifies.
func fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "pk-" + hex.EncodeToString(sum[:8])
}
