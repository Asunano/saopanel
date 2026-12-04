// Package archive builds and extracts zip / tar.gz bundles for the file
// manager.
//
// Extraction is the security-sensitive direction. Every entry name is reduced
// to a relative path before it touches the filesystem; absolute paths, drive
// letters, "..", NUL, symlinks, hardlinks and device nodes are refused. The
// archive is unpacked into a fresh panel-owned staging directory, and only the
// top-level tree is then moved into the user's target through the safety
// pipeline, so an attacker never controls a path the extractor writes to.
package archive

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Format is the supported archive container.
type Format string

const (
	FormatTarGz Format = "tar.gz"
	FormatZip   Format = "zip"
)

// Extraction quotas. They bound both the archive and the work a single request
// can force the panel to do.
const (
	MaxEntries     = 5000
	MaxFileBytes   = 128 << 20
	MaxTotalBytes  = 512 << 20
	MaxCompressEnt = 100000
)

// Errors callers branch on.
var (
	ErrUnsafeEntry = errors.New("archive: unsafe entry")
	ErrLimit       = errors.New("archive: extraction limit exceeded")
	ErrFormat      = errors.New("archive: unsupported format")
)

// Source is one path to add. Name is the archive-relative root (normally the
// base name).
type Source struct {
	Path string
	Name string
}

// Stats reports what one operation did.
type Stats struct {
	Files   int    `json:"files"`
	Dirs    int    `json:"dirs"`
	Bytes   int64  `json:"bytes"`
	Skipped int    `json:"skipped_symlinks,omitempty"`
	Entries int    `json:"entries"`
	Format  string `json:"format"`
}

// Detect picks a format from the file name. Only the two v1 containers exist;
// a .tar or .gz is refused instead of guessed.
func Detect(name string) (Format, error) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return FormatTarGz, nil
	case strings.HasSuffix(lower, ".zip"):
		return FormatZip, nil
	default:
		return "", fmt.Errorf("%w: %s (want .tar.gz, .tgz or .zip)", ErrFormat, filepath.Base(name))
	}
}

// SafeRelative validates an archive entry name and returns the slash-separated
// relative path to create. It intentionally rejects anything that is not
// already clean: accepting "a/../b" and normalising it is how zip-slip bugs
// stay alive.
func SafeRelative(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: empty or NUL name", ErrUnsafeEntry)
	}
	slash := strings.ReplaceAll(name, "\\", "/")
	// "tar czf x ." spells the root and every entry below it with a leading
	// "./". Strip exactly that prefix before the cleanliness check; a "." in the
	// middle ("a/./b") is still refused below.
	for strings.HasPrefix(slash, "./") {
		slash = slash[2:]
	}
	if slash == "" || slash == "." {
		// The archive root entry itself: nothing to create, nothing to escape.
		return "", nil
	}
	if strings.HasPrefix(slash, "/") || path.IsAbs(slash) {
		return "", fmt.Errorf("%w: absolute path %q", ErrUnsafeEntry, name)
	}
	if len(slash) >= 2 && slash[1] == ':' {
		return "", fmt.Errorf("%w: drive-qualified path %q", ErrUnsafeEntry, name)
	}
	clean := path.Clean(slash)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: escapes the target directory %q", ErrUnsafeEntry, name)
	}
	if clean != strings.TrimSuffix(slash, "/") {
		return "", fmt.Errorf("%w: unclean path %q", ErrUnsafeEntry, name)
	}
	return clean, nil
}

// quota enforces the per-entry and total bounds while streaming.
type quota struct {
	total   int64
	entries int
}

func (q *quota) addEntry() error {
	q.entries++
	if q.entries > MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrLimit, MaxEntries)
	}
	return nil
}

func (q *quota) addBytes(n int64) error {
	q.total += n
	if q.total > MaxTotalBytes {
		return fmt.Errorf("%w: more than %d bytes", ErrLimit, MaxTotalBytes)
	}
	return nil
}
