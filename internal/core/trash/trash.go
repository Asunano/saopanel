// Package trash keeps deleted files recoverable for a configurable window.
//
// Layout under the root (normally <data>/state/trash):
//
//	entries/<id>/meta.json   original path, time, size, hash, actor, expiry
//	entries/<id>/payload     the file or directory as it was
//
// Moving user data in and out is the pipeline's job (OpTrash / OpRestore):
// this package only owns the metadata and the final removal of a trash entry,
// which must not go through the user-file snapshot path.
package trash

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultKeep is the v1.0 retention window.
const DefaultKeep = 7 * 24 * time.Hour

// ErrNotFound is returned when an entry id does not exist.
var ErrNotFound = errors.New("trash: entry not found")

// Entry is the metadata of one deleted path.
type Entry struct {
	ID           string    `json:"id"`
	OriginalPath string    `json:"original_path"`
	DeletedAt    time.Time `json:"deleted_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	Size         int64     `json:"size"`
	Dir          bool      `json:"dir"`
	SHA256       string    `json:"sha256"`
	Actor        string    `json:"actor"`
}

// Options configures a Store. Root is mandatory.
type Options struct {
	Root string
	Keep time.Duration
	Now  func() time.Time
}

// Store manages one trash root.
type Store struct {
	root string
	keep time.Duration
	now  func() time.Time
}

// New builds a store. A missing root means the caller is on the `module list`
// path and every operation refuses with a clear error.
func New(o Options) *Store {
	if o.Keep <= 0 {
		o.Keep = DefaultKeep
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{root: o.Root, keep: o.Keep, now: o.Now}
}

func (s *Store) Root() string { return s.root }

// Keep is the retention window this store applies to new entries.
func (s *Store) Keep() time.Duration { return s.keep }

func (s *Store) ready() error {
	if s.root == "" {
		return errors.New("trash: store root is empty")
	}
	return nil
}

// EntryDir is where one entry's metadata and payload live.
func (s *Store) EntryDir(id string) string {
	return filepath.Join(s.root, "entries", safeID(id))
}

// Payload is the path the pipeline moves the deleted file to.
func (s *Store) Payload(id string) string {
	return filepath.Join(s.EntryDir(id), "payload")
}

// NewID returns a random, filesystem-safe entry id.
func (s *Store) NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// WriteMeta persists the entry after the pipeline has moved its payload.
func (s *Store) WriteMeta(e Entry) error {
	if err := s.ready(); err != nil {
		return err
	}
	if e.ID == "" || e.OriginalPath == "" {
		return errors.New("trash: entry id and original path are required")
	}
	if e.DeletedAt.IsZero() {
		e.DeletedAt = s.now().UTC()
	}
	if e.ExpiresAt.IsZero() {
		e.ExpiresAt = e.DeletedAt.Add(s.keep)
	}
	dir := s.EntryDir(e.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), raw, 0o600)
}

// List returns entries newest first. Expired entries are not hidden from the
// caller; PurgeExpired removes them.
func (s *Store) List() ([]Entry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.root, "entries")
	des, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		e, err := s.Get(de.Name())
		if err != nil {
			continue // a corrupt/orphaned entry must not break the whole list
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeletedAt.After(out[j].DeletedAt) })
	return out, nil
}

// Get loads one entry.
func (s *Store) Get(id string) (Entry, error) {
	if err := s.ready(); err != nil {
		return Entry{}, err
	}
	if !validID(id) {
		return Entry{}, ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(s.EntryDir(id), "meta.json"))
	if os.IsNotExist(err) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return Entry{}, fmt.Errorf("trash: corrupt entry %s: %w", id, err)
	}
	if e.ID == "" {
		e.ID = id
	}
	return e, nil
}

// RemoveEntry deletes the metadata and any remaining payload. Callers use it
// after a successful restore (payload already moved away) and for purge.
func (s *Store) RemoveEntry(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	dir := s.EntryDir(id)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return ErrNotFound
	}
	return os.RemoveAll(dir)
}

// Clear removes every entry.
func (s *Store) Clear() (int, error) {
	entries, err := s.List()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if err := s.RemoveEntry(e.ID); err == nil {
			n++
		}
	}
	return n, nil
}

// PurgeExpired removes entries whose retention window has passed.
func (s *Store) PurgeExpired() (int, error) {
	entries, err := s.List()
	if err != nil {
		return 0, err
	}
	now := s.now()
	n := 0
	for _, e := range entries {
		expires := e.ExpiresAt
		if expires.IsZero() {
			expires = e.DeletedAt.Add(s.keep)
		}
		if expires.After(now) {
			continue
		}
		if err := s.RemoveEntry(e.ID); err == nil {
			n++
		}
	}
	return n, nil
}

// Fingerprint describes a path before it is deleted. Files hash their bytes;
// directories hash the sorted relative names, sizes and modes, which is cheap
// enough for a multi-gigabyte tree and still detects a different tree.
func Fingerprint(path string) (sha string, size int64, dir bool, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", 0, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(path)
		if err != nil {
			return "", 0, false, err
		}
		return hashString("link:" + link), int64(len(link)), false, nil
	}
	if !info.IsDir() {
		sum, n, err := hashFile(path)
		return sum, n, false, err
	}
	h := sha256.New()
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(path, p)
		if err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			size += fi.Size()
		}
		fmt.Fprintf(h, "%s\x00%d\x00%s\n", filepath.ToSlash(rel), fi.Size(), fi.Mode())
		return nil
	})
	if err != nil {
		return "", 0, false, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, true, nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func safeID(id string) string {
	if validID(id) {
		return id
	}
	return strings.ReplaceAll(strconv.Quote(id), string(os.PathSeparator), "_")
}
