package provider

// Key material for the provider table (08 §6 ①).
//
// The master key is the only secret this package owns. It lives next to the
// data it protects (<data_dir>/ai/master.key, 0600, directory 0700) so a data
// backup carries both halves — losing it means every stored key is
// unrecoverable, and restoring it is the only way to read them again. That is
// the honest trade: the alternative (key in the database, or in the config) is
// a secret sitting next to the ciphertext with no boundary at all.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// masterKeyBytes is AES-256.
const masterKeyBytes = 32

// ErrKeyMismatch is returned when a stored ciphertext cannot be opened with the
// current master key: the key was replaced or restored from elsewhere, and the
// message has to say which.
var ErrKeyMismatch = errors.New("provider: master key does not match the stored ciphertext; restore ai/master.key from the same backup as the database")

var (
	keyMu    sync.Mutex
	keyCache = map[string][]byte{}
)

// ErrKeyMissing is returned when stored ciphertexts exist but their key file is
// gone. Generating a new key here would be the worst possible behaviour: every
// stored credential becomes permanently undecryptable, silently.
var ErrKeyMissing = errors.New("provider: the AI master key is missing but stored provider keys exist; restore it from a backup")

// MasterKey loads the master key at keyPath, creating it on first use.
//
// Creation is the only write this package performs; it is a credential file,
// like the node token, not a user file (lint-arch rule 12 exemption). keyPath is
// the file, not a directory: internal/paths owns the layout.
func MasterKey(keyPath string) ([]byte, error) {
	return loadKey(keyPath, true)
}

// loadKey reads the key; create says whether a missing file may be replaced by
// a new one. provider.New passes false when the database already holds
// ciphertexts, so the two cases stay apart: a fresh install creates a key, a
// restored database without its key fails loudly.
func loadKey(path string, create bool) ([]byte, error) {

	keyMu.Lock()
	defer keyMu.Unlock()
	if k, ok := keyCache[path]; ok {
		return k, nil
	}

	key, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(key) != masterKeyBytes {
			return nil, fmt.Errorf("provider: %s holds %d bytes, want %d", path, len(key), masterKeyBytes)
		}
	case errors.Is(err, fs.ErrNotExist):
		if !create {
			return nil, ErrKeyMissing
		}
		key, err = createMasterKey(path)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("provider: read master key: %w", err)
	}
	keyCache[path] = key
	return key, nil
}

// ResetKeyCache drops the cached master keys. Tests call it after replacing a
// key file; the panel never does.
func ResetKeyCache() {
	keyMu.Lock()
	defer keyMu.Unlock()
	keyCache = map[string][]byte{}
}

func createMasterKey(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("provider: create ai dir: %w", err)
	}
	key := make([]byte, masterKeyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("provider: generate master key: %w", err)
	}
	// The only credential write in the panel, so the guarantees live here:
	//   - 0600 from the first byte, never a wider mode fixed up afterwards;
	//   - O_EXCL refuses to overwrite an existing key (replacing it silently
	//     would make every stored ciphertext unreadable for good);
	//   - O_NOFOLLOW refuses to follow a symlink planted in ai/ (a link to
	//     /etc/shadow would otherwise make us write through it).
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("provider: create master key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("provider: write master key: %w", err)
	}
	return key, nil
}

// seal encrypts plaintext and returns base64(nonce||ciphertext||tag).
func seal(key, plaintext []byte) (string, error) {
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("provider: nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// open reverses seal. A failure is reported as ErrKeyMismatch: GCM cannot tell
// a wrong key from a corrupted blob, and both mean "this key file does not
// belong to this database".
func open(key []byte, blob string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("%w (ciphertext is not base64)", ErrKeyMismatch)
	}
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("%w (ciphertext is truncated)", ErrKeyMismatch)
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return "", ErrKeyMismatch
	}
	return string(plain), nil
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("provider: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("provider: %w", err)
	}
	return gcm, nil
}

// Mask is the only spelling of a key the API or the UI may show.
func Mask(last4 string) string {
	if last4 == "" {
		return ""
	}
	return "sk-****" + last4
}

// last4 returns the trailing four characters of a key, never more.
func last4(key string) string {
	key = strings.TrimSpace(key)
	if len(key) <= 4 {
		return strings.Repeat("*", len(key))
	}
	return key[len(key)-4:]
}
