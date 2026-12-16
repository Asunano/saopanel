package dockerregistry

// AES-256-GCM sealing of one registry password. The key file is created 0600
// with O_EXCL on the first write and never replaced: opening an existing blob
// with a missing key must fail loudly, because silently generating a new key
// would orphan every stored password.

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

type cipherKey struct {
	path string
	mu   sync.Mutex
	key  []byte
}

func newCipherKey(path string) *cipherKey { return &cipherKey{path: path} }

// exists reports whether the key file is present. It never creates it.
func (c *cipherKey) exists() bool {
	_, err := os.Stat(c.path)
	return err == nil
}

// load returns the key. create controls whether a missing file is generated;
// only seal passes true.
func (c *cipherKey) load(create bool) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.key) == keyBytes {
		return c.key, nil
	}
	raw, err := os.ReadFile(c.path)
	switch {
	case err == nil:
		if len(raw) != keyBytes {
			return nil, fmt.Errorf("docker registry key %s holds %d bytes, want %d",
				c.path, len(raw), keyBytes)
		}
		if err := os.Chmod(c.path, 0o600); err != nil {
			return nil, fmt.Errorf("secure docker registry key: %w", err)
		}
		c.key = raw
		return c.key, nil
	case errors.Is(err, fs.ErrNotExist) && !create:
		return nil, ErrCiphertext
	case errors.Is(err, fs.ErrNotExist):
		raw, err = c.create()
		if err != nil {
			return nil, err
		}
		c.key = raw
		return c.key, nil
	default:
		return nil, fmt.Errorf("read docker registry key: %w", err)
	}
}

func (c *cipherKey) create() ([]byte, error) {
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create docker registry secret dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("secure docker registry secret dir: %w", err)
	}
	key := make([]byte, keyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate docker registry key: %w", err)
	}
	f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return os.ReadFile(c.path)
		}
		return nil, fmt.Errorf("create docker registry key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("write docker registry key: %w", err)
	}
	return key, nil
}

func (c *cipherKey) seal(plaintext, id string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", nil
	}
	key, err := c.load(true)
	if err != nil {
		return "", err
	}
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("docker registry nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), registryAAD(id))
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
	key, err := c.load(false)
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
	plain, err := gcm.Open(nil, nonce, body, registryAAD(id))
	if err != nil {
		return "", ErrCiphertext
	}
	return string(plain), nil
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("docker registry cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("docker registry gcm: %w", err)
	}
	return gcm, nil
}

func registryAAD(id string) []byte { return []byte("saopanel/docker-registry/v1/" + id) }
