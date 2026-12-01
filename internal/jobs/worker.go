package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs/appinstall"
)

// backupRate is the code-level IO cap from 01 §1.5: 50MB/s keeps a backup from
// saturating a cheap disk even when the cgroup weight is ignored.
const backupRate = 50 << 20

// ReportFunc publishes progress. The child throttles before calling it, so a
// fast copy does not turn into thousands of UPDATEs (01 §2.8).
type ReportFunc func(percent int, message string)

// execute runs one job kind. It never touches SQLite: the caller owns the
// progress sink and the log, which keeps this function testable with a temp
// directory and no database.
func execute(ctx context.Context, cs childSpec, rep ReportFunc, logw io.Writer) error {
	spec := cs.Spec
	switch spec.Kind {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop, KindAppReload:
		return appinstall.RunForJob(ctx, appinstall.JobRequest{
			AppID: spec.Target, Kind: string(spec.Kind), AppsRoot: spec.AppsRoot,
			UnitDir: spec.UnitDir, ManifestDir: spec.ManifestDir, DBPath: cs.DBPath,
			DockerSocket: os.Getenv("SAOPANEL_DOCKER_SOCKET"),
		}, rep, logw)
	case KindBackup:
		return backup(ctx, spec.Target, spec.Dest, rep, logw)
	case KindScan:
		return scan(ctx, spec.Target, rep, logw)
	case KindCronRun:
		if spec.Cron != nil {
			return runCronTask(ctx, spec, rep, logw)
		}
		return runCommand(ctx, spec.Command, rep, logw)
	case KindProbe:
		return probe(ctx, spec.ProbeSec, rep)
	case KindSiteBackup:
		return siteBackup(ctx, spec, rep, logw)
	case KindSiteRestore, KindSiteClone:
		return siteStage(ctx, spec, rep, logw)
	case KindDatabaseDump:
		return databaseDump(ctx, spec, rep, logw)
	case KindDatabaseImport:
		return databaseImport(ctx, spec, rep, logw)
	default:
		return fmt.Errorf("unknown job kind %q", spec.Kind)
	}
}

func siteBackup(ctx context.Context, spec Spec, rep ReportFunc, logw io.Writer) error {
	b := spec.Backup
	if b == nil {
		return errors.New("site_backup: missing backup payload")
	}
	var snap struct {
		Name            string   `json:"name"`
		Domains         []string `json:"domains"`
		Runtime         string   `json:"runtime"`
		Template        string   `json:"template"`
		TemplateVersion int      `json:"template_version"`
		Version         int      `json:"version"`
	}
	_ = json.Unmarshal([]byte(b.SiteJSON), &snap)
	estimate, err := bkp.EstimateTree(b.Root)
	if err != nil {
		return fmt.Errorf("estimate site tree: %w", err)
	}
	estimate += int64(len(b.Conf))
	databases := make([]bkp.DatabaseSource, 0, len(b.Databases))
	for _, dump := range b.Databases {
		estimate += dump.SizeBytes
		databases = append(databases, bkp.DatabaseSource{
			ServerID: dump.ServerID, Database: dump.Database, Engine: dump.Engine,
			Tool: dump.Tool, Charset: dump.Charset, BackupName: dump.BackupName,
			SourcePath: dump.SourcePath, SizeBytes: dump.SizeBytes,
			SHA256: dump.SHA256, CreatedAt: dump.CreatedAt,
		})
	}
	if err := bkp.CheckDisk(filepath.Dir(b.Archive), estimate); err != nil {
		return fmt.Errorf("insufficient_disk: %w", err)
	}
	fmt.Fprintf(logw, "site backup %s -> %s\n", b.SiteID, b.Archive)
	res, err := bkp.CreateArchive(ctx, bkp.CreateRequest{
		BackupID: b.ID, SiteID: b.SiteID, SiteName: snap.Name,
		Domains: snap.Domains, Runtime: snap.Runtime, Template: snap.Template,
		TemplateV: snap.TemplateVersion, SiteJSON: b.SiteJSON, Conf: b.Conf,
		Root: b.Root, Archive: b.Archive, Node: "local", Actor: b.Actor,
		Tool: b.Tool, Rate: backupRate, Databases: databases,
	})
	if err != nil {
		return err
	}
	// The archive is written by this root job child, but the panel is the
	// process that opens it again for restore and serves the download. Hand the
	// file to the panel account now; a root:root 0600 archive left restore
	// failing with permission denied on every multi-user deployment.
	if err := publishDatabaseArtifact(b.Archive, RunAsService); err != nil {
		return fmt.Errorf("publish site archive: %w", err)
	}
	fmt.Fprintf(logw, "site backup ready: %d bytes sha256=%s files=%d\n",
		res.Size, res.SHA256, res.Manifest.FilesCount)
	rep(100, "backup ready")
	return nil
}

func siteStage(ctx context.Context, spec Spec, rep ReportFunc, logw io.Writer) error {
	b := spec.Backup
	if b == nil {
		return fmt.Errorf("%s: missing backup payload", spec.Kind)
	}
	if err := os.RemoveAll(b.Staging); err != nil {
		return fmt.Errorf("clean staging: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(b.Staging)
		}
	}()
	fmt.Fprintf(logw, "%s: stage %s -> %s\n", spec.Kind, b.Archive, b.Staging)
	staged, err := bkp.StageArchive(ctx, bkp.StageRequest{
		Archive: b.Archive, Dir: b.Staging, ExpectedSiteID: b.SiteID,
	})
	if err != nil {
		return err
	}
	if len(staged.Databases) > 0 {
		if err := allowPanelDatabaseRead(b.Staging); err != nil {
			return fmt.Errorf("make staged database dumps readable: %w", err)
		}
	}
	fmt.Fprintf(logw, "%s: staged %d files, %d bytes, config sha256=%s\n",
		spec.Kind, staged.Files, staged.Bytes, staged.Manifest.ConfigSHA256)
	rep(100, "archive staged")
	ok = true
	return nil
}

func backup(ctx context.Context, src, dst string, rep ReportFunc, logw io.Writer) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	lim := newLimiter(backupRate)
	if !info.IsDir() {
		return backupFile(ctx, src, dst, info, rep, logw, lim)
	}
	total, err := dirSize(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	fmt.Fprintf(logw, "backup %s -> %s (%d bytes)\n", src, dst, total)
	return copyTree(ctx, src, dst, total, rep, lim)
}

func backupFile(ctx context.Context, src, dst string, info os.FileInfo, rep ReportFunc, logw io.Writer, lim *limiter) error {
	target := dst
	if st, err := os.Stat(dst); err == nil && st.IsDir() {
		target = filepath.Join(dst, filepath.Base(src))
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	fmt.Fprintf(logw, "backup %s -> %s (%d bytes)\n", src, target, info.Size())
	var copied int64
	if err := copyFile(ctx, src, target, info.Mode(), rep, &copied, info.Size(), lim); err != nil {
		return err
	}
	rep(100, fmt.Sprintf("copied %d bytes", copied))
	return nil
}

func copyTree(ctx context.Context, src, dst string, total int64, rep ReportFunc, lim *limiter) error {
	var copied int64
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(ctx, path, target, info.Mode(), rep, &copied, total, lim)
	})
}

// copyFile streams in 1MB chunks: the whole point of the child process is that
// neither this buffer nor the file ever lands in the panel's heap.
func copyFile(ctx context.Context, src, dst string, mode os.FileMode, rep ReportFunc, copied *int64, total int64, lim *limiter) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			*copied += int64(n)
			if err := lim.wait(ctx, n); err != nil {
				return err
			}
			if total > 0 {
				rep(int(*copied*100/total), "")
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	return out.Sync()
}

func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func scan(ctx context.Context, root string, rep ReportFunc, logw io.Writer) error {
	var files, dirs int
	var bytes int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			dirs++
			return nil
		}
		files++
		if info, ierr := d.Info(); ierr == nil {
			bytes += info.Size()
		}
		if files%1000 == 0 {
			rep(0, fmt.Sprintf("scanned %d files, %d dirs, %d bytes", files, dirs, bytes))
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(logw, "scan %s: %d files, %d dirs, %d bytes\n", root, files, dirs, bytes)
	rep(100, fmt.Sprintf("%d files, %d dirs, %d bytes", files, dirs, bytes))
	return nil
}

func probe(ctx context.Context, seconds int, rep ReportFunc) error {
	if seconds <= 0 {
		seconds = 30
	}
	for i := 0; i < seconds; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		rep((i+1)*100/seconds, fmt.Sprintf("%d/%d seconds", i+1, seconds))
	}
	return nil
}

// limiter paces writes to a byte rate. A nil limiter is unlimited.
type limiter struct {
	rate  int64
	start time.Time
	sent  int64
}

func newLimiter(rate int64) *limiter {
	if rate <= 0 {
		return nil
	}
	return &limiter{rate: rate, start: time.Now()}
}

func (l *limiter) wait(ctx context.Context, n int) error {
	if l == nil {
		return ctx.Err()
	}
	l.sent += int64(n)
	want := time.Duration(float64(l.sent) / float64(l.rate) * float64(time.Second))
	delay := want - time.Since(l.start)
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// reporter drops progress writes that are neither 5% nor 10s apart.
type reporter struct {
	mu      sync.Mutex
	lastPct int
	lastAt  time.Time
	step    time.Duration
	write   func(int, string)
	now     func() time.Time
}

func newReporter(write func(int, string)) *reporter {
	return &reporter{lastPct: -100, step: 10 * time.Second, write: write, now: time.Now}
}

func (r *reporter) Report(pct int, msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pct < 100 && pct-r.lastPct < 5 && r.now().Sub(r.lastAt) < r.step {
		return
	}
	r.lastPct = pct
	r.lastAt = r.now()
	r.write(pct, msg)
}

// runCommand runs one scheduled task's argv.
//
// No shell: the task stores an argv, so a command cannot smuggle a pipe or a
// substitution past the person who wrote it. Output goes to the job log, which
// is where the history view reads it from.
func runCommand(ctx context.Context, argv []string, rep ReportFunc, logw io.Writer) error {
	if len(argv) == 0 {
		return fmt.Errorf("cron_run: empty command")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout = logw
	cmd.Stderr = logw
	// A task inherits the child's environment, which is the panel's: no PATH
	// games, no shell startup files, nothing the user did not ask for.
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cron_run: %w", err)
	}
	rep(100, "已执行")
	return nil
}
