package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const sqliteBusyTimeout = 5 * time.Second

// canonicalSQLitePath is the only place a browser-supplied SQLite path becomes a
// filesystem path. It resolves the leaf symlink, then checks containment
// component by component; a string-prefix check would let /srv/db-evil through
// an allowlist of /srv/db.
func (m *Module) canonicalSQLitePath(raw string) (string, error) {
	if len(m.deps.AllowDirs) == 0 {
		return "", coded(CodeSQLiteDisabled, "SQLite registration is disabled: database.sqlite_allow_dirs is empty")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", coded(CodePathInvalid, "sqlite_path is required")
	}
	if strings.ContainsRune(raw, 0) || hasDotDot(raw) {
		return "", coded(CodePathInvalid, "sqlite_path must not contain .. or NUL")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", coded(CodePathInvalid, "sqlite_path is not a usable path")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", coded(CodeUnreadable, "sqlite_path cannot be resolved")
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", coded(CodeUnreadable, "sqlite_path cannot be read")
	}
	if !info.Mode().IsRegular() {
		return "", coded(CodeNotRegular, "sqlite_path must be a regular file")
	}
	roots, err := m.allowRoots()
	if err != nil {
		return "", err
	}
	if !underAny(roots, real) {
		return "", coded(CodePathOutside, "sqlite_path is outside database.sqlite_allow_dirs")
	}
	if m.protectedPath(real) {
		return "", coded(CodePathProtected, "sqlite_path is a panel or app internal database")
	}
	return real, nil
}

func (m *Module) allowRoots() ([]string, error) {
	roots := make([]string, 0, len(m.deps.AllowDirs))
	seen := map[string]bool{}
	for _, raw := range m.deps.AllowDirs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			continue
		}
		if !seen[real] {
			seen[real] = true
			roots = append(roots, real)
		}
	}
	if len(roots) == 0 {
		return nil, coded(CodeAllowDirs, "database.sqlite_allow_dirs has no usable directory")
	}
	return roots, nil
}

func (m *Module) protectedPath(real string) bool {
	dataDir := strings.TrimSpace(m.deps.DataDir)
	if dataDir == "" {
		return false
	}
	dataAbs, err := filepath.Abs(dataDir)
	if err != nil {
		return true
	}
	if real == filepath.Join(dataAbs, "saopanel.db") ||
		real == filepath.Join(dataAbs, "saopanel.db-wal") ||
		real == filepath.Join(dataAbs, "saopanel.db-shm") {
		return true
	}
	appsRoot := strings.TrimSpace(m.deps.AppsRoot)
	if appsRoot == "" {
		appsRoot = filepath.Join(dataAbs, "apps")
	}
	for _, root := range []string{
		appsRoot,
		filepath.Join(dataAbs, "agent"),
		filepath.Join(dataAbs, "secrets"),
		filepath.Join(dataAbs, "backups"),
		filepath.Join(dataAbs, "site-conf"),
	} {
		if within(root, real) {
			return true
		}
	}
	return false
}

func hasDotDot(raw string) bool {
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func underAny(roots []string, path string) bool {
	for _, root := range roots {
		if within(root, path) {
			return true
		}
	}
	return false
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func openSQLite(ctx context.Context, path string) (*sql.DB, error) {
	dsn := sqliteFileURI(path) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, coded(CodeUnreadable, "cannot open sqlite database")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	pingCtx, cancel := context.WithTimeout(ctx, sqliteBusyTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, coded(CodeUnreadable, "cannot read sqlite database")
	}
	if _, err := db.ExecContext(pingCtx, "PRAGMA query_only=ON"); err != nil {
		db.Close()
		return nil, coded(CodeReadOnly, "cannot enforce sqlite read-only mode")
	}
	return db, nil
}

func sqliteFileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func tableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type IN ('table','view') AND name = ?`, name).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func sqliteLabel(path string) string {
	return fmt.Sprintf("sqlite:%s", filepath.Base(path))
}
