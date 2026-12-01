package loglife

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"saopanel/internal/config"
)

func testManager(t *testing.T, dir string, p config.LogLifecycleSettings, now time.Time) *Manager {
	t.Helper()
	if len(p.Dirs) == 0 {
		p.Dirs = []string{dir}
	}
	m, err := New(Options{
		Policy: p, AllowedRoots: []string{dir},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func policy(keep, age int, compress bool) config.LogLifecycleSettings {
	return config.LogLifecycleSettings{
		Enabled: true, MaxSizeMB: 1, MaxAgeDays: age,
		KeepFiles: keep, Compress: compress, Schedule: "daily",
	}
}

// The daily schedule is 03:20, not "any time in hour 3". A tick at 03:00
// must wait for the configured minute; a panel that was down can still catch
// up later in the day.
func TestDailyDueHonoursTheScheduledMinute(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 3, 20, 0, 0, time.UTC)
	m := testManager(t, dir, policy(3, 7, false), now)
	m.lastRun = time.Date(2026, 11, 30, 3, 20, 0, 0, time.UTC)

	if m.due(time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)) {
		t.Fatal("daily run fired before 03:20")
	}
	if !m.due(now) {
		t.Fatal("daily run did not fire at 03:20")
	}
	if !m.due(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatal("daily run did not catch up after a missed window")
	}
}

func writeGzip(t *testing.T, path, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	if _, err := io.WriteString(zw, body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunRotatesCompressesAndPrunes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	body := strings.Repeat("line\n", 300000) // >1MB, forces the size rule
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	for i := 1; i <= 4; i++ {
		writeGzip(t, filepath.Join(dir, "app.log.20261101-00000"+string(rune('0'+i))+".gz"), "old")
	}
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local)
	m := testManager(t, dir, policy(2, 7, true), now)
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Rotated != 1 || report.Compressed != 1 {
		t.Fatalf("report = %+v", report)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != 0 {
		t.Fatalf("active log was not recreated: %v %v", info, err)
	}
	matches, _ := filepath.Glob(path + ".*.gz")
	if len(matches) != 2 {
		t.Fatalf("archives = %v, want 2 (keep_files)", matches)
	}
	sort.Strings(matches)
	f, err := os.Open(matches[len(matches)-1])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if len(got) != len(body) {
		t.Fatalf("archive bytes = %d, want %d", len(got), len(body))
	}
	// copytruncate must leave the writer's descriptor usable: this is why the
	// in-process path does not rename nginx/php-fpm logs.
	if _, err := writer.WriteString("after-rotation\n"); err != nil {
		t.Fatalf("writer descriptor was severed: %v", err)
	}
	active, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(active), "after-rotation") {
		t.Fatalf("new write did not reach the active log: %v %q", err, active)
	}
	status := m.Status()
	if len(status.Dirs) != 1 || status.Dirs[0].Files == 0 {
		t.Fatalf("status stats do not walk nested files: %+v", status.Dirs)
	}
}

func TestDisabledLeavesFilesAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := policy(3, 7, true)
	p.Enabled = false
	m := testManager(t, dir, p, time.Now())
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !report.Disabled {
		t.Fatalf("report = %+v, want Disabled", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("disabled run touched the log: %v", err)
	}
}

func TestSymlinkEscapeIsRejected(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.log"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	p := policy(3, 7, true)
	p.Dirs = []string{link}
	m, err := New(Options{Policy: p, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Rotated != 0 || report.Errors == 0 {
		t.Fatalf("report = %+v, want a refused escape", report)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret.log")); err != nil {
		t.Fatalf("outside file was touched: %v", err)
	}
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func smallActive(t *testing.T, dir string, now time.Time) string {
	t.Helper()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("fresh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, path, now)
	return path
}

// The regression this test pins: an idle active log used to skip retention
// entirely because prune ran only after rotateFile.
func TestRunPrunesStaleArchiveWithoutRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local)
	smallActive(t, dir, now)
	old := filepath.Join(dir, "app.log.20261129-000000.gz")
	writeGzip(t, old, "old")
	touch(t, old, now.AddDate(0, 0, -3))

	m := testManager(t, dir, policy(3, 1, true), now)
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Rotated != 0 || report.Deleted != 1 {
		t.Fatalf("report = %+v, want no rotation and one deletion", report)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale archive survived: %v", err)
	}
}

func TestRunKeepFilesPrunesWithoutRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local)
	smallActive(t, dir, now)
	archives := []string{
		filepath.Join(dir, "app.log.20261129-000000.gz"),
		filepath.Join(dir, "app.log.20261130-000000.gz"),
		filepath.Join(dir, "app.log.20261201-000000.gz"),
	}
	for _, path := range archives {
		writeGzip(t, path, "archive")
		touch(t, path, now.AddDate(0, 0, -1))
	}

	m := testManager(t, dir, policy(1, 30, true), now)
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Rotated != 0 || report.Deleted != 2 || report.Errors != 0 {
		t.Fatalf("report = %+v, want two deletions and no errors", report)
	}
	for _, path := range archives[:2] {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old archive %s survived: %v", path, err)
		}
	}
	if _, err := os.Stat(archives[2]); err != nil {
		t.Fatalf("newest archive was removed: %v", err)
	}
}

func TestPruneLeavesForeignAndBrokenArchives(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local)
	smallActive(t, dir, now)
	old := now.AddDate(0, 0, -10)
	foreign := []string{
		"app.log.bak",
		"app.log.notes.gz",
		"app.log.1",
		"app.log.2026-12-01.gz",
	}
	for _, name := range foreign {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
			t.Fatal(err)
		}
		touch(t, path, old)
	}
	empty := filepath.Join(dir, "app.log.20261130-000000.gz")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, empty, old)
	broken := filepath.Join(dir, "app.log.20261129-000000.gz")
	if err := os.WriteFile(broken, []byte("not a gzip stream"), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, broken, old)

	m := testManager(t, dir, policy(3, 1, true), now)
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 0 || report.Errors != 0 {
		t.Fatalf("report = %+v, want nothing deleted and no errors", report)
	}
	for _, name := range append(append([]string{}, foreign...), filepath.Base(empty), filepath.Base(broken)) {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
}

func TestPruneReportsRemovalErrors(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local)
	smallActive(t, dir, now)
	old := filepath.Join(dir, "app.log.20261129-000000.gz")
	writeGzip(t, old, "old")
	touch(t, old, now.AddDate(0, 0, -3))

	prev := removeArchive
	removeArchive = func(string) error { return os.ErrPermission }
	t.Cleanup(func() { removeArchive = prev })

	m := testManager(t, dir, policy(3, 1, true), now)
	report, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 0 || report.Errors == 0 {
		t.Fatalf("report = %+v, want a reported removal error and no deletion", report)
	}
	if len(report.Dirs) != 1 || len(report.Dirs[0].Errors) == 0 {
		t.Fatalf("per-directory errors = %+v", report.Dirs)
	}
	if !strings.Contains(report.Dirs[0].Errors[0], filepath.Base(old)) {
		t.Fatalf("error does not name the archive: %q", report.Dirs[0].Errors[0])
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("archive should still exist after a failed removal: %v", err)
	}
}

func TestNormalizeRejectsOutsideRoots(t *testing.T) {
	root := t.TempDir()
	_, err := config.NormalizeLogLifecycle(config.LogLifecycleSettings{
		Enabled: true, Dirs: []string{t.TempDir()}, MaxSizeMB: 1,
		MaxAgeDays: 7, KeepFiles: 3, Compress: true, Schedule: "daily",
	}, []string{root})
	if err == nil {
		t.Fatal("accepted a directory outside the allowed roots")
	}
}
