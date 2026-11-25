package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"

	_ "modernc.org/sqlite"
)

func sqliteDump(ctx context.Context, d *protocol.DatabaseRun, rep ReportFunc, logw io.Writer) error {
	info, err := os.Stat(d.SQLite)
	if err != nil {
		return fmt.Errorf("sqlite source: %w", err)
	}
	if err := checkDatabaseDisk(d, info.Size()); err != nil {
		return err
	}
	tmp := d.Archive + ".tmp"
	_ = os.Remove(tmp) // VACUUM INTO refuses to overwrite an existing file
	if err := sqliteVacuumInto(ctx, d.SQLite, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if f, err := os.OpenFile(tmp, os.O_RDWR, 0); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
	if err := os.Rename(tmp, d.Archive); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	pruneDatabaseBackups(filepath.Dir(d.Archive), d.Prefix, d.Keep)
	fmt.Fprintf(logw, "sqlite dump ready: %s\n", d.Archive)
	rep(100, "sqlite dump ready")
	return nil
}

// sqliteVacuumInto writes a consistent snapshot through SQLite itself instead
// of copying the main database file. A plain copy misses transactions still in
// the WAL; VACUUM INTO includes them and works on a read-only source.
func sqliteVacuumInto(ctx context.Context, source, target string) error {
	p := filepath.ToSlash(source)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := u.Query()
	q.Set("mode", "ro")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return fmt.Errorf("sqlite snapshot: %w", err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+sqliteString(target)); err != nil {
		return fmt.Errorf("sqlite snapshot: %w", err)
	}
	return nil
}

func sqliteString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func sqliteRestore(ctx context.Context, d *protocol.DatabaseRun, rep ReportFunc, logw io.Writer) error {
	if err := checkDatabaseDisk(d, fileSize(d.Archive)); err != nil {
		return err
	}
	safety := d.Staging
	if safety == "" {
		safety = d.SQLite + ".saopanel-safety"
	}
	if _, err := os.Stat(d.SQLite); err == nil {
		// A byte copy of the main file would miss transactions still in the
		// WAL, so the rollback snapshot has to come from SQLite itself.
		_ = os.Remove(safety)
		if err := sqliteVacuumInto(ctx, d.SQLite, safety); err != nil {
			return fmt.Errorf("pre-restore safety copy: %w", err)
		}
		_ = os.Chmod(safety, 0o600)
		defer os.Remove(safety)
	}
	tmp := d.SQLite + ".tmp"
	if err := copyRestoreFile(ctx, d.Archive, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, d.SQLite); err != nil {
		_ = os.Remove(tmp)
		if _, safetyErr := os.Stat(safety); safetyErr == nil {
			_ = copyRestoreFile(context.Background(), safety, d.SQLite+".rollback")
			if rollbackErr := os.Rename(d.SQLite+".rollback", d.SQLite); rollbackErr == nil {
				_ = os.Remove(d.SQLite + "-wal")
				_ = os.Remove(d.SQLite + "-shm")
			}
		}
		return fmt.Errorf("sqlite restore: %w", err)
	}
	// The restored file is a complete snapshot. A stale WAL from the previous
	// database would otherwise be replayed on top of it.
	_ = os.Remove(d.SQLite + "-wal")
	_ = os.Remove(d.SQLite + "-shm")
	rep(100, "sqlite restore ready")
	fmt.Fprintf(logw, "sqlite restore ready: %s\n", d.SQLite)
	return nil
}
