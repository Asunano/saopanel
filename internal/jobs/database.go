package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/pkg/protocol"

	_ "modernc.org/sqlite"
)

const databaseRate = 50 << 20

func databaseDump(ctx context.Context, spec Spec, rep ReportFunc, logw io.Writer) error {
	d := spec.Database
	if d == nil {
		return errors.New("database_dump: missing payload")
	}
	if d.Engine == "sqlite" {
		return sqliteDump(ctx, d, rep, logw)
	}
	if err := checkDatabaseDisk(d, d.Estimate); err != nil {
		return err
	}
	secret, err := readJobSecret(d.Secret)
	if err != nil {
		return err
	}
	defer os.Remove(d.Secret)
	tmp := d.Archive + ".tmp"
	if err := runDumpCommand(ctx, d, secret, tmp, logw); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, d.Archive); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("database dump rename: %w", err)
	}
	pruneDatabaseBackups(filepath.Dir(d.Archive), d.Prefix, d.Keep)
	fmt.Fprintf(logw, "database dump ready: %s\n", d.Archive)
	rep(100, "database dump ready")
	return nil
}

func databaseImport(ctx context.Context, spec Spec, rep ReportFunc, logw io.Writer) error {
	d := spec.Database
	if d == nil {
		return errors.New("database_import: missing payload")
	}
	if d.Engine == "sqlite" {
		if d.Operation == "import" {
			return errors.New("database_import: sqlite import is not supported")
		}
		return sqliteRestore(ctx, d, rep, logw)
	}
	if d.Operation == "import" {
		// The uploaded staging file is not a retained backup.
		defer os.Remove(d.Archive)
	}
	if err := checkDatabaseDisk(d, 1<<20); err != nil {
		return err
	}
	secret, err := readJobSecret(d.Secret)
	if err != nil {
		return err
	}
	defer os.Remove(d.Secret)
	success := false
	if d.DropOnFailure != "" {
		defer func() {
			if !success {
				dropCloneTarget(ctx, d, secret, logw)
			}
		}()
	}
	if d.Staging == "" {
		d.Staging = d.Archive + ".safety"
	}
	if err := runDumpCommand(ctx, d, secret, d.Staging, logw); err != nil {
		return fmt.Errorf("pre-restore safety dump: %w", err)
	}
	defer os.Remove(d.Staging)
	if err := importFile(ctx, d, secret, d.Archive, logw); err != nil {
		fmt.Fprintf(logw, "import failed; restoring pre-restore safety dump\n")
		if rbErr := importFile(ctx, d, secret, d.Staging, logw); rbErr != nil {
			return fmt.Errorf("import failed and rollback failed: %v (rollback: %w)", err, rbErr)
		}
		return fmt.Errorf("import failed; original data restored: %w", err)
	}
	success = true
	rep(100, "database import ready")
	return nil
}

// dropCloneTarget removes the database a failed clone created. The clone
// module has already validated the name; quoting here is defense in depth.
func dropCloneTarget(ctx context.Context, d *protocol.DatabaseRun, password string, logw io.Writer) {
	target := d.DropOnFailure
	if target == "" {
		return
	}
	var args []string
	var tool string
	if d.Engine == "mysql" {
		tool = "mysql"
		args = []string{"--host=" + d.Host, "--port=" + d.Port, "--user=" + d.User,
			"--execute=DROP DATABASE IF EXISTS `" + strings.ReplaceAll(target, "`", "``") + "`"}
	} else {
		tool = "psql"
		args = []string{"--host=" + d.Host, "--port=" + d.Port, "--username=" + d.User,
			"--dbname=postgres", "-c", `DROP DATABASE IF EXISTS "` + strings.ReplaceAll(target, `"`, `""`) + `"`}
	}
	if _, err := exec.LookPath(tool); err != nil {
		fmt.Fprintf(logw, "clone cleanup tool missing: %s\n", tool)
		return
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = databaseEnv(d, password)
	cmd.Stdout = logw
	cmd.Stderr = logw
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(logw, "clone cleanup failed for %s: %v\n", target, err)
	}
}

func importFile(ctx context.Context, d *protocol.DatabaseRun, password, input string, logw io.Writer) error {
	f, err := os.Open(input)
	if err != nil {
		return err
	}
	defer f.Close()
	return runImportCommand(ctx, d, password, f, logw)
}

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

func checkDatabaseDisk(d *protocol.DatabaseRun, estimate int64) error {
	if estimate <= 0 {
		estimate = 1 << 20
	}
	return bkp.CheckDisk(filepath.Dir(d.Archive), estimate)
}

func readJobSecret(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("database job needs a secret file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("database secret: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", errors.New("database secret permissions are too broad")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("database secret: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

func runDumpCommand(ctx context.Context, d *protocol.DatabaseRun, password, output string, logw io.Writer) error {
	tool, args := dumpCommand(d)
	if _, err := exec.LookPath(tool); err != nil {
		return fmt.Errorf("database_dump_tool_missing: %s", tool)
	}
	out, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = databaseEnv(d, password)
	cmd.Stdout = &rateWriter{ctx: ctx, w: out, lim: newLimiter(databaseRate)}
	cmd.Stderr = logw
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", tool, err)
	}
	return out.Sync()
}

func runImportCommand(ctx context.Context, d *protocol.DatabaseRun, password string, input io.Reader, logw io.Writer) error {
	tool, args := importCommand(d)
	if _, err := exec.LookPath(tool); err != nil {
		return fmt.Errorf("database_import_tool_missing: %s", tool)
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = databaseEnv(d, password)
	cmd.Stdin = &rateReader{ctx: ctx, r: input, lim: newLimiter(databaseRate)}
	cmd.Stdout = logw
	cmd.Stderr = logw
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", tool, err)
	}
	return nil
}

func dumpCommand(d *protocol.DatabaseRun) (string, []string) {
	switch d.Engine {
	case "mysql":
		return "mysqldump", []string{
			"--host=" + d.Host, "--port=" + d.Port, "--user=" + d.User,
			"--single-transaction", "--quick", "--skip-lock-tables",
			"--no-tablespaces", "--routines", "--events", "--databases", d.Database,
		}
	case "postgres":
		return "pg_dump", []string{
			"--host=" + d.Host, "--port=" + d.Port, "--username=" + d.User,
			"--dbname=" + d.Database, "--no-owner", "--no-privileges",
			"--clean", "--if-exists", "--format=plain",
		}
	default:
		return "", nil
	}
}

func importCommand(d *protocol.DatabaseRun) (string, []string) {
	switch d.Engine {
	case "mysql":
		return "mysql", []string{
			"--host=" + d.Host, "--port=" + d.Port, "--user=" + d.User, "--database=" + d.Database,
		}
	case "postgres":
		return "psql", []string{
			"--host=" + d.Host, "--port=" + d.Port, "--username=" + d.User,
			"--dbname=" + d.Database, "-v", "ON_ERROR_STOP=1",
		}
	default:
		return "", nil
	}
}

func databaseEnv(d *protocol.DatabaseRun, password string) []string {
	env := append([]string{}, os.Environ()...)
	switch d.Engine {
	case "mysql":
		env = append(env, "MYSQL_PWD="+password)
	case "postgres":
		env = append(env, "PGPASSWORD="+password)
	}
	return env
}

type rateWriter struct {
	ctx context.Context
	w   io.Writer
	lim *limiter
}

func (w *rateWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, err
	}
	if w.lim != nil {
		if err := w.lim.wait(w.ctx, n); err != nil {
			return n, err
		}
	}
	return n, nil
}

type rateReader struct {
	ctx context.Context
	r   io.Reader
	lim *limiter
}

func (r *rateReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 && r.lim != nil {
		if waitErr := r.lim.wait(r.ctx, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func pruneDatabaseBackups(dir, prefix string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) <= keep {
		return
	}
	for _, f := range files[keep:] {
		_ = os.Remove(f.path)
	}
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 1 << 20
}

func noopReport(int, string) {}

func copyRestoreFile(ctx context.Context, src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	var copied int64
	return copyFile(ctx, src, dst, 0o600, noopReport, &copied, info.Size(), newLimiter(databaseRate))
}
