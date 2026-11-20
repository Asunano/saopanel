package agentcore

// The filesystem edge of the site surface: one directory, one file, and the
// include pointer that ties them to nginx.
//
// Every write here is atomic (temp file + rename) and every path is derived from
// the configured roots, never from a caller's string.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ensureRoot creates the web root, and - only when it created the directory -
// drops a placeholder index.html.
//
// The distinction is the whole point: an existing directory belongs to the
// operator and may hold a site that is merely not indexed yet. A directory the
// panel just created holds nothing, and a fresh site that answers 403 because
// the root is empty looks broken to the person who just clicked "create".
func ensureRoot(root, id string) error {
	created := false
	if fi, err := os.Stat(root); os.IsNotExist(err) {
		created = true
		_ = fi
	} else if err != nil {
		return fmt.Errorf("inspect web root: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		// EROFS is not a permissions problem the operator can fix with chmod:
		// the unit lists /www in ReadWritePaths, a path that does not exist when
		// the unit starts stays read-only, and install.sh is what creates it.
		// Say so instead of leaving a bare "read-only file system".
		if errors.Is(err, syscall.EROFS) {
			return fmt.Errorf("create web root: %w: %s does not exist and cannot be created from here; "+
				"create it before saopanel-agent starts (install.sh does)", err, root)
		}
		return fmt.Errorf("create web root: %w", err)
	}
	if !created {
		return nil
	}
	index := filepath.Join(root, "index.html")
	body := "<!doctype html>\n<html><head><meta charset=\"utf-8\">" +
		"<title>" + id + "</title></head>\n<body><h1>" + id + "</h1>" +
		"<p>This site is served by saopanel. Replace this file with your own index.html.</p>" +
		"</body></html>\n"
	if err := writeAtomic(index, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}
	return nil
}

// writeAtomic writes to a temp file in the same directory and renames it, so a
// reader never sees half a config.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".saopanel-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
