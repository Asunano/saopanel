// Package node holds the agent-side SQLite schema migrations. They are embedded
// separately from the panel migrations in the parent directory: the agent owns
// its own database file (state/node.db) and its own schema_migrations table, so
// list/read here must never see panel *.sql files. A //go:embed pattern cannot
// reach into another directory, which is why this is its own package rather
// than a second FS in saopanel/migrations.
package node

import (
	"embed"
	"io/fs"
	"sort"
	"strings"
)

//go:embed *.sql
var fsys embed.FS

// List returns migration filenames in ascending order. Names are basenames
// (0001_init.sql): they are both the sort key and the schema_migrations version
// stored by the agent store.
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

// Read returns the body of one migration named as List returned it.
func Read(name string) (string, error) {
	b, err := fsys.ReadFile(name)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
