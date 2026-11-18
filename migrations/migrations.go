// Package migrations holds the SQL schema migrations, embedded into the binary
// so a fresh install needs no migration tool on the host (golang-migrate is
// still used by operators for manual/offline runs).
package migrations

import (
	"embed"
	"io/fs"
	"sort"
	"strings"
)

//go:embed *.sql
var fsys embed.FS

// List returns migration filenames in ascending order.
func List() ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// Read returns the body of one migration.
func Read(name string) (string, error) {
	b, err := fsys.ReadFile(name)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
