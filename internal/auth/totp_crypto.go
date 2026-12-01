package auth

// The TOTP secret is encrypted with AES-256-GCM. Its key is a credential file
// under <state>/secrets/auth.key, next to (not inside) the database: a copy of
// saopanel.db alone cannot produce a valid code, and a backup that restores
// the database without this file makes an enabled second factor unverifiable.
// The panel then fails loudly instead of silently disabling 2FA.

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
	"sync"
)

const (
	authKeyBytes = 32
)

var (
	authKeyAAD = []byte("saopanel/auth/totp/v1")

	authKeyMu    sync.Mutex
	authKeyCache = map[string][]byte{}
)

// ResetTOTPKeyCache drops cached keys. Tests call it after replacing a key
// file; a running panel never needs to.
func ResetTOTPKeyCache() {
	authKeyMu.Lock()
	defer authKeyMu.Unlock()
	authKeyCache = map[string][]byte{}
}

// loadOrCreateAuthKey reads the key, creating it only when the database has no
// ciphertext yet. hasCiphertext is checked by NewWithKey before this call.
func loadOrCreateAuthKey(path string, hasCiphertext bool) ([]byte, error) {
	authKeyMu.Lock()
	defer authKeyMu.Unlock()
	if key, ok := authKeyCache[path]; ok {
		return key, nil
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("auth: %s is a symlink, refusing to use it as the TOTP key", path)
	}

	key, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(key) != authKeyBytes {
			return nil, fmt.Errorf("auth: %s holds %d bytes, want %d", path, len(key), authKeyBytes)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("auth: secure TOTP key: %w", err)
		}
		if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("auth: secure secrets dir: %w", err)
		}
	case errors.Is(err, fs.ErrNotExist):
		if hasCiphertext {
			return nil, ErrTOTPKeyMissing
		}
		key, err = createAuthKey(path)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("auth: read TOTP key: %w", err)
	}
	authKeyCache[path] = key
	return key, nil
}

func createAuthKey(path string) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("auth: create secrets dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("auth: secure secrets dir: %w", err)
	}
	key := make([]byte, authKeyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("auth: generate TOTP key: %w", err)
	}
	// 0600 from the first byte; O_EXCL refuses to orphan existing ciphertext;
	// O_NOFOLLOW refuses a planted symlink. This is the narrow credential
	// write exemption in lint-arch.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollowFlag, 0o600)
	if err != nil {
		return nil, fmt.Errorf("auth: create TOTP key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("auth: write TOTP key: %w", err)
	}
	return key, nil
}

func sealAuthSecret(key []byte, plaintext string) (string, error) {
	gcm, err := authAEAD(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("auth: TOTP nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), authKeyAAD)
	return base64.StdEncoding.EncodeToString(out), nil
}

func openAuthSecret(key []byte, blob string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("%w (secret is not base64)", ErrTOTPKeyMismatch)
	}
	gcm, err := authAEAD(key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("%w (secret is truncated)", ErrTOTPKeyMismatch)
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, authKeyAAD)
	if err != nil {
		return "", ErrTOTPKeyMismatch
	}
	return string(plain), nil
}

func authAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	return gcm, nil
}
