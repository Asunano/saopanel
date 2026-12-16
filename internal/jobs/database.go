package jobs

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	bkp "saopanel/internal/backup"
	"saopanel/pkg/protocol"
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
	secret, err := readJobSecret(d)
	if err != nil {
		return err
	}
	if strings.TrimSpace(d.Secret) != "" && !databaseSocketMode(d) {
		defer os.Remove(d.Secret)
	}
	tmp := d.Archive + ".tmp"
	if err := runDumpCommand(ctx, d, secret, tmp, logw); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := publishDatabaseDump(tmp, d); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("database dump rename: %w", err)
	}
	if err := publishDatabaseArtifact(d.Archive, d.PublishUser); err != nil {
		_ = os.Remove(d.Archive)
		return err
	}
	pruneDatabaseBackups(filepath.Dir(d.Archive), d.Prefix, d.Keep)
	fmt.Fprintf(logw, "database dump ready: %s\n", d.Archive)
	rep(100, "database dump ready")
	return nil
}

// publishDatabaseDump renames a finished dump into place. NoOverwrite uses a
// hard link first: link fails atomically when the target exists, so an export
// can never replace a file created after the panel's preflight check.
func publishDatabaseDump(tmp string, d *protocol.DatabaseRun) error {
	if !d.NoOverwrite {
		return os.Rename(tmp, d.Archive)
	}
	if err := os.Link(tmp, d.Archive); err == nil {
		return os.Remove(tmp)
	} else if errors.Is(err, os.ErrExist) {
		return err
	}
	// Filesystems without hard links: recheck and use the historical rename.
	if _, err := os.Lstat(d.Archive); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, d.Archive)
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
	return databaseImportRun(ctx, d, rep, logw, databaseRestoreOps{})
}

type databaseRestoreOps struct {
	dump       func(context.Context, *protocol.DatabaseRun, string, string, io.Writer) error
	importFile func(context.Context, *protocol.DatabaseRun, string, string, io.Writer) error
}

func (o databaseRestoreOps) withDefaults() databaseRestoreOps {
	if o.dump == nil {
		o.dump = runDumpCommand
	}
	if o.importFile == nil {
		o.importFile = importFile
	}
	return o
}

func databaseImportRun(ctx context.Context, d *protocol.DatabaseRun, rep ReportFunc, logw io.Writer, ops databaseRestoreOps) error {
	ops = ops.withDefaults()
	if d.Operation == "import" {
		// The uploaded staging file is not a retained backup.
		defer os.Remove(d.Archive)
	}
	if err := checkDatabaseDisk(d, 1<<20); err != nil {
		return err
	}
	secret, err := readJobSecret(d)
	if err != nil {
		return err
	}
	if strings.TrimSpace(d.Secret) != "" && !databaseSocketMode(d) {
		defer os.Remove(d.Secret)
	}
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
	if err := ops.dump(ctx, d, secret, d.Staging, logw); err != nil {
		return fmt.Errorf("pre-restore safety dump: %w", err)
	}
	removeStaging := false
	defer func() {
		if removeStaging {
			_ = os.Remove(d.Staging)
		}
	}()
	if err := ops.importFile(ctx, d, secret, d.Archive, logw); err != nil {
		fmt.Fprintf(logw, "import failed; restoring pre-restore safety dump\n")
		if rbErr := ops.importFile(ctx, d, secret, d.Staging, logw); rbErr != nil {
			return fmt.Errorf("import failed and rollback failed: %v (rollback: %w)", err, rbErr)
		}
		removeStaging = true
		return fmt.Errorf("import failed; original data restored: %w", err)
	}
	removeStaging = true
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
	if d.Engine == "mysql" {
		args = mysqlConnectionArgs(d)
		args = append(args,
			"--execute=DROP DATABASE IF EXISTS `"+strings.ReplaceAll(target, "`", "``")+"`")
	} else {
		args = postgresConnectionArgs(d)
		args = append(args, "--dbname=postgres", "-c",
			`DROP DATABASE IF EXISTS "`+strings.ReplaceAll(target, `"`, `""`)+`"`)
	}
	tool := importTool(d)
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
	// A dump the panel downloads is .sql.gz by name, and an uploaded file may be
	// either plain SQL or gzip. Detect the magic rather than trusting the name,
	// so both forms reach the import client as text.
	buffered := bufio.NewReaderSize(f, 64<<10)
	reader := io.Reader(buffered)
	if magic, _ := buffered.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return fmt.Errorf("database import: read gzip: %w", err)
		}
		defer gz.Close()
		reader = gz
	}
	return runImportCommand(ctx, d, password, reader, logw)
}

func checkDatabaseDisk(d *protocol.DatabaseRun, estimate int64) error {
	if estimate <= 0 {
		estimate = 1 << 20
	}
	return bkp.CheckDisk(filepath.Dir(d.Archive), estimate)
}

func readJobSecret(d *protocol.DatabaseRun) (string, error) {
	if d == nil {
		return "", errors.New("database job needs a payload")
	}
	// Socket authentication uses peer/OS identity. There is no password file to
	// read, and asking for one would make a legitimate socket job fail before it
	// reaches the database.
	if databaseSocketMode(d) {
		return "", nil
	}
	path := strings.TrimSpace(d.Secret)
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
