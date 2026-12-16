package sshtargets

// The SSH credential is sealed with AES-256-GCM before it is written to SQLite.
// The key lives at state/secrets/ssh.key, next to (not inside) the database, so
// a copy of saopanel.db alone cannot recover a password or private key. The
// associated data binds the ciphertext to one target id: a row cannot be
// swapped with another target's credential and still decrypt.
//
// The key file is a credential like auth.key and ai/master.key. It is created
// 0600 with O_EXCL and never replaced: a missing key with existing ciphertext
// must fail loudly rather than silently orphan every stored credential.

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
)

const (
	cipherPrefix = "v1:"
	keyBytes     = 32
)

// ErrCiphertext is a blob that cannot be opened with this key. It never names
// the plaintext or the target's credential.
var ErrCiphertext = errors.New("ssh target credential cannot be decrypted")

type cipherKey struct {
	path string
	mu   sync.Mutex
	key  []byte
}

func newCipherKey(path string) *cipherKey {
	return &cipherKey{path: path}
}

func (c *cipherKey) load() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.key) == keyBytes {
		return c.key, nil
	}
	raw, err := os.ReadFile(c.path)
	switch {
	case err == nil:
		if len(raw) != keyBytes {
			return nil, fmt.Errorf("ssh target key %s holds %d bytes, want %d", c.path, len(raw), keyBytes)
		}
		if err := os.Chmod(c.path, 0o600); err != nil {
			return nil, fmt.Errorf("secure ssh target key: %w", err)
		}
		c.key = raw
		return c.key, nil
	case errors.Is(err, fs.ErrNotExist):
		raw, err = c.create()
		if err != nil {
			return nil, err
		}
		c.key = raw
		return c.key, nil
	default:
		return nil, fmt.Errorf("read ssh target key: %w", err)
	}
}

func (c *cipherKey) create() ([]byte, error) {
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create ssh secret dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("secure ssh secret dir: %w", err)
	}
	key := make([]byte, keyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate ssh target key: %w", err)
	}
	// O_EXCL refuses to replace a key another process just created;
	// O_NOFOLLOW refuses a symlink planted in the secrets directory.
	f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollowFlag, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			// Another panel won the race; read the winner instead of failing.
			return os.ReadFile(c.path)
		}
		return nil, fmt.Errorf("create ssh target key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("write ssh target key: %w", err)
	}
	return key, nil
}

func (c *cipherKey) seal(plaintext, id string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", errors.New("ssh target credential is empty")
	}
	key, err := c.load()
	if err != nil {
		return "", err
	}
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("ssh target nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), targetAAD(id))
	return cipherPrefix + base64.StdEncoding.EncodeToString(out), nil
}

func (c *cipherKey) open(blob, id string) (string, error) {
	if !strings.HasPrefix(blob, cipherPrefix) {
		return "", ErrCiphertext
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(blob, cipherPrefix))
	if err != nil {
		return "", ErrCiphertext
	}
	key, err := c.load()
	if err != nil {
		return "", err
	}
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", ErrCiphertext
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, targetAAD(id))
	if err != nil {
		return "", ErrCiphertext
	}
	return string(plain), nil
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("ssh target cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("ssh target gcm: %w", err)
	}
	return gcm, nil
}

func targetAAD(id string) []byte {
	return []byte("saopanel/ssh-target/v1/" + id)
}
