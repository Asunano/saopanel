// Package dbpassword is the panel's encrypted store of database passwords the
// panel itself created or changed (plan 21 P9-2 §3.1.3).
//
// It is deliberately separate from the panel database: the ciphertext lives in
// one file under state/secrets and the AES-256-GCM key lives next to it, so a
// copy of saopanel.db alone cannot reveal a password. A backup that restores
// state/secrets carries both halves; losing the key means the stored passwords
// are unrecoverable, and the API then says "not saved" rather than inventing a
// value.
//
// What is stored is only a password the panel set. An account that existed
// before the panel touched it has no entry: the engine does not publish
// passwords, so the page offers a reset instead of a reveal.
package dbpassword

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// keyBytes is AES-256.
	keyBytes = 32
	// storeVersion guards the JSON shape for a later migration.
	storeVersion = 1
	// aadPrefix binds one ciphertext to the account it belongs to, so a blob
	// copied to another entry cannot be opened there.
	aadPrefix = "saopanel/dbpassword/v1/"
)

// ErrKeyMissing is returned when ciphertext exists but its key file is gone.
// Generating a new key would make every stored password permanently unreadable.
var ErrKeyMissing = errors.New("dbpassword: the password key is missing but stored passwords exist")

// ErrKeyMismatch is returned when a blob cannot be opened with the current key.
var ErrKeyMismatch = errors.New("dbpassword: the key does not match the stored password")

// Secret is one stored password and its provenance. The value never leaves this
// package except through Get.
type Secret struct {
	Password  string    `json:"-"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// entry is the on-disk record: ciphertext plus metadata, never the password.
type entry struct {
	Server    string    `json:"server"`
	User      string    `json:"user"`
	Host      string    `json:"host"`
	Blob      string    `json:"blob"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is one key file plus one ciphertext file. All access is serialised:
// writes are whole-file atomic renames, so two concurrent writes must not build
// two payloads from the same snapshot.
type Store struct {
	keyPath  string
	dataPath string

	mu      sync.Mutex
	key     []byte
	entries map[string]entry
	loaded  bool
}

// Open loads or creates the key and reads the ciphertext file. The directory is
// created 0700 and the files are 0600. keyPath and dataPath are absolute paths
// owned by internal/paths; this package does not choose a tree.
func Open(keyPath, dataPath string) (*Store, error) {
	keyPath = strings.TrimSpace(keyPath)
	dataPath = strings.TrimSpace(dataPath)
	if !filepath.IsAbs(keyPath) || !filepath.IsAbs(dataPath) {
		return nil, errors.New("dbpassword: key and store paths must be absolute")
	}
	s := &Store{keyPath: keyPath, dataPath: dataPath, entries: map[string]entry{}}
	s.mu.Lock()
	if err := s.lock(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// Has reports whether the store is wired. A nil store answers false, which the
// API turns into 503 rather than treating it as "no password saved".
func (s *Store) Has() bool { return s != nil }

// Put stores one password. source names the operation ("user.create",
// "user.password", "root.password") for display, never for authentication.
func (s *Store) Put(serverID, user, host, password, source string) error {
	if s == nil {
		return errors.New("dbpassword: no store")
	}
	serverID, user = strings.TrimSpace(serverID), strings.TrimSpace(user)
	host = strings.TrimSpace(host)
	if serverID == "" || user == "" {
		return errors.New("dbpassword: server and user are required")
	}
	if strings.ContainsRune(password, 0) || strings.ContainsAny(password, "\r\n") || password == "" {
		return errors.New("dbpassword: the password is empty or contains a NUL/newline")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	blob, err := s.sealLocked(serverID, user, host, password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	s.entries[entryKey(serverID, user, host)] = entry{
		Server: serverID, User: user, Host: host, Blob: blob,
		Source: strings.TrimSpace(source), UpdatedAt: now,
	}
	return s.flushLocked()
}

// Get returns one stored password. found is false when the panel never saved
// one (an external account); that is not an error and must not read as a wrong
// key.
func (s *Store) Get(serverID, user, host string) (Secret, bool, error) {
	if s == nil {
		return Secret{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return Secret{}, false, err
	}
	e, ok := s.entries[entryKey(serverID, user, host)]
	if !ok {
		return Secret{}, false, nil
	}
	password, err := s.openLocked(e)
	if err != nil {
		return Secret{}, false, err
	}
	return Secret{Password: password, Source: e.Source, UpdatedAt: e.UpdatedAt}, true, nil
}

// Delete removes one stored password. A missing entry is success.
func (s *Store) Delete(serverID, user, host string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	key := entryKey(serverID, user, host)
	if _, ok := s.entries[key]; !ok {
		return nil
	}
	delete(s.entries, key)
	return s.flushLocked()
}

// entryKey joins the account parts with NUL, a byte none of them can contain
// (the agent validates names and host patterns).
func entryKey(server, user, host string) string {
	return strings.TrimSpace(server) + "\x00" + strings.TrimSpace(user) + "\x00" + strings.TrimSpace(host)
}

// lock prepares the secret directory and loads the key.
func (s *Store) lock() error {
	dir := filepath.Dir(s.keyPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("dbpassword: create secrets dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("dbpassword: secure secrets dir: %w", err)
	}
	hasStore := false
	if _, statErr := os.Stat(s.dataPath); statErr == nil {
		hasStore = true
	}
	key, err := readOrCreateKey(s.keyPath, hasStore)
	if err != nil {
		return err
	}
	s.key = key
	return nil
}

// loadLocked reads the ciphertext file once. A missing file is an empty store.
func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	raw, err := os.ReadFile(s.dataPath)
	if errors.Is(err, fs.ErrNotExist) {
		s.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("dbpassword: read store: %w", err)
	}
	var doc struct {
		Version int     `json:"version"`
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("dbpassword: parse store: %w", err)
	}
	if doc.Version != storeVersion {
		return fmt.Errorf("dbpassword: store version %d is not supported", doc.Version)
	}
	for _, e := range doc.Entries {
		s.entries[entryKey(e.Server, e.User, e.Host)] = e
	}
	s.loaded = true
	return nil
}

// flushLocked writes the whole map atomically: a temp file in the same
// directory, chmod 0600 before rename, then rename. A crash leaves the old file
// intact and no partially written secret.
func (s *Store) flushLocked() error {
	doc := struct {
		Version int     `json:"version"`
		Entries []entry `json:"entries"`
	}{Version: storeVersion, Entries: make([]entry, 0, len(s.entries))}
	for _, key := range sortedEntryKeys(s.entries) {
		doc.Entries = append(doc.Entries, s.entries[key])
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("dbpassword: encode store: %w", err)
	}
	dir := filepath.Dir(s.dataPath)
	tmp, err := os.CreateTemp(dir, ".dbpassword-*")
	if err != nil {
		return fmt.Errorf("dbpassword: create temp store: %w", err)
	}
	tmpName := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		discard()
		return fmt.Errorf("dbpassword: secure temp store: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		discard()
		return fmt.Errorf("dbpassword: write temp store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("dbpassword: close temp store: %w", err)
	}
	if err := os.Rename(tmpName, s.dataPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("dbpassword: replace store: %w", err)
	}
	return nil
}

// sealLocked encrypts one password with the account as AAD.
func (s *Store) sealLocked(server, user, host, password string) (string, error) {
	gcm, err := aead(s.key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("dbpassword: nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, []byte(password), accountAAD(server, user, host))
	return base64.StdEncoding.EncodeToString(out), nil
}

// openLocked reverses sealLocked.
func (s *Store) openLocked(e entry) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(e.Blob)
	if err != nil {
		return "", fmt.Errorf("%w (not base64)", ErrKeyMismatch)
	}
	gcm, err := aead(s.key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("%w (truncated)", ErrKeyMismatch)
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, accountAAD(e.Server, e.User, e.Host))
	if err != nil {
		return "", ErrKeyMismatch
	}
	return string(plain), nil
}

func accountAAD(server, user, host string) []byte {
	return []byte(aadPrefix + server + "\x00" + user + "\x00" + host)
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("dbpassword: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("dbpassword: %w", err)
	}
	return gcm, nil
}

// readOrCreateKey reads the key, creating it only when no store file exists. A
// store with entries and no key is ErrKeyMissing: generating a replacement would
// silently destroy every saved password.
func readOrCreateKey(path string, hasStore bool) ([]byte, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("dbpassword: %s is a symlink", path)
	}
	key, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(key) != keyBytes {
			return nil, fmt.Errorf("dbpassword: %s holds %d bytes, want %d", path, len(key), keyBytes)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("dbpassword: secure key: %w", err)
		}
		return key, nil
	case errors.Is(err, fs.ErrNotExist):
		if hasStore {
			return nil, ErrKeyMissing
		}
		key := make([]byte, keyBytes)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, fmt.Errorf("dbpassword: generate key: %w", err)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, fmt.Errorf("dbpassword: create key: %w", err)
		}
		defer f.Close()
		if _, err := f.Write(key); err != nil {
			return nil, fmt.Errorf("dbpassword: write key: %w", err)
		}
		return key, nil
	default:
		return nil, fmt.Errorf("dbpassword: read key: %w", err)
	}
}

func sortedEntryKeys(m map[string]entry) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	// Deterministic output keeps two saves of the same set byte-identical.
	sort.Strings(keys)
	return keys
}
