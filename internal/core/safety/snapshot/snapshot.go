// Package snapshot stores the "before" image of every path a write touches.
//
// Layout under <data>/snapshots:
//
//	<id>/manifest.json
//	<id>/files/0, 1, …
//
// A file up to 4MB is copied in full and can be rolled back. Anything larger
// (or a directory) is recorded as metadata only and marked no_rollback: the
// pipeline still audits it, but it refuses to pretend it can restore a 2GB
// file it never copied. Snapshots are kept for seven days.
//
// This package never mutates a user path. Restoring is the pipeline's job,
// because pipeline is the single place allowed to write or delete (05 §M1-B).
package snapshot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Limits from 05 §M1-B.
const (
	FullMax = 4 << 20
	KeepFor = 7 * 24 * time.Hour
)

// File is one captured path.
type File struct {
	Path       string `json:"path"`
	Exists     bool   `json:"exists"`
	Mode       uint32 `json:"mode,omitempty"`
	UID        int    `json:"uid,omitempty"`
	GID        int    `json:"gid,omitempty"`
	HasOwner   bool   `json:"has_owner,omitempty"`
	Size       int64  `json:"size,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	NoRollback bool   `json:"no_rollback,omitempty"`
	Stored     string `json:"stored,omitempty"` // relative to the snapshot dir
}

// Manifest is the whole set captured for one write operation.
type Manifest struct {
	ID         string    `json:"id"`
	Tool       string    `json:"tool"`
	Actor      string    `json:"actor"`
	CreatedAt  time.Time `json:"created_at"`
	Files      []File    `json:"files"`
	NoRollback bool      `json:"no_rollback"`
}

// Store writes and reads snapshot directories.
type Store struct {
	root    string
	keep    time.Duration
	fullMax int64
	now     func() time.Time
}

// Options are the overridable knobs (tests shorten the clock or the cap).
type Options struct {
	Keep    time.Duration
	FullMax int64
	Now     func() time.Time
}

// New builds a store rooted at dataDir/snapshots.
func New(root string, o Options) *Store {
	if o.Keep <= 0 {
		o.Keep = KeepFor
	}
	if o.FullMax <= 0 {
		o.FullMax = FullMax
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{root: root, keep: o.Keep, fullMax: o.FullMax, now: o.Now}
}

// Root is the directory snapshots live in.
func (s *Store) Root() string { return s.root }

// Take captures paths and returns the manifest. Missing paths are recorded as
// Exists=false: rolling back a created file means deleting it, so "it was not
// there" is itself a fact worth keeping.
func (s *Store) Take(ctx context.Context, tool, actor string, paths []string) (*Manifest, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.root, id)
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, fmt.Errorf("snapshot: create dir: %w", err)
	}
	m := &Manifest{ID: id, Tool: tool, Actor: actor, CreatedAt: s.now().UTC()}
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		f, err := s.capture(ctx, dir, p, len(m.Files))
		if err != nil {
			return nil, err
		}
		if f.NoRollback {
			m.NoRollback = true
		}
		m.Files = append(m.Files, f)
	}
	if err := writeManifest(dir, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) capture(ctx context.Context, dir, path string, index int) (File, error) {
	f := File{Path: path}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("snapshot: stat %s: %w", path, err)
	}
	f.Exists = true
	f.Mode = uint32(info.Mode().Perm())
	f.UID, f.GID, f.HasOwner = ownerOf(info)
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		// Directories are not copied: a tree snapshot is a backup job, not a
		// safety net. Symlinks are refused by policy before we get here.
		f.NoRollback = true
		return f, nil
	}
	f.Size = info.Size()
	if info.Size() > s.fullMax {
		f.NoRollback = true
		return f, nil
	}
	sum, n, err := copyAndHash(ctx, path, filepath.Join(dir, "files", fmt.Sprint(index)))
	if err != nil {
		return f, fmt.Errorf("snapshot: copy %s: %w", path, err)
	}
	f.SHA256 = sum
	f.Size = n
	f.Stored = filepath.Join("files", fmt.Sprint(index))
	return f, nil
}

// Load reads a manifest by id.
func (s *Store) Load(id string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(s.root, id, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("snapshot: load %s: %w", id, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("snapshot: parse %s: %w", id, err)
	}
	return &m, nil
}

// Stored resolves a file's copy inside the snapshot.
func (s *Store) Stored(m *Manifest, f File) string {
	if f.Stored == "" {
		return ""
	}
	return filepath.Join(s.root, m.ID, f.Stored)
}

// Purge removes snapshot directories older than KeepFor. It returns how many
// were deleted. Failure on one directory does not stop the others.
func (s *Store) Purge() (int, error) {
	entries, err := os.ReadDir(s.root)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := s.now().Add(-s.keep)
	removed := 0
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.root, e.Name())); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// IDs lists snapshot ids, newest first, for diagnostics.
func (s *Store) IDs() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

func copyAndHash(ctx context.Context, src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			out.Close()
			return "", 0, err
		}
		r, rerr := in.Read(buf)
		if r > 0 {
			if _, werr := out.Write(buf[:r]); werr != nil {
				out.Close()
				return "", 0, werr
			}
			h.Write(buf[:r])
			n += int64(r)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return "", 0, rerr
		}
	}
	if err := out.Close(); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func writeManifest(dir string, m *Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "manifest.json.tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "manifest.json"))
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("snapshot: random: %w", err)
	}
	return "s" + hex.EncodeToString(b), nil
}
