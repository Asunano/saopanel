package jobs

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func noReport(int, string) {}

// TestURLCheckRefusesLoopbackWithoutOptIn: the guard is enforced when the child
// runs, not just when the form saves.
func TestURLCheckRefusesLoopbackWithoutOptIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	spec := Spec{Kind: KindCronRun, RuntimeMaxSec: 5}
	c := protocol.CronTask{Type: "url", URL: srv.URL}
	err := runURLCheck(context.Background(), spec, c, noReport, io.Discard)
	if err == nil {
		t.Fatal("a loopback URL ran without allow_private")
	}
	c.AllowPrivate = true
	if err := runURLCheck(context.Background(), spec, c, noReport, io.Discard); err != nil {
		t.Fatalf("allow_private URL failed: %v", err)
	}
}

func TestURLCheckAssertsStatusKeywordAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Probe") != "yes" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "healthy")
	}))
	defer srv.Close()
	spec := Spec{Kind: KindCronRun, RuntimeMaxSec: 5}
	c := protocol.CronTask{Type: "url", URL: srv.URL, AllowPrivate: true,
		Method: "GET", Headers: map[string]string{"X-Probe": "yes"},
		ExpectStatus: 200, ExpectContains: "healthy"}
	if err := runURLCheck(context.Background(), spec, c, noReport, io.Discard); err != nil {
		t.Fatalf("matching check failed: %v", err)
	}
	c.ExpectContains = "degraded"
	if err := runURLCheck(context.Background(), spec, c, noReport, io.Discard); err == nil {
		t.Fatal("a missing keyword was accepted")
	}
}

// TestExecuteDispatchesATypedCronRun: the worker switch is what connects a
// stored type to the executor; a payload that reaches the child but not the
// dispatcher is a task that silently does nothing.
func TestExecuteDispatchesATypedCronRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	spec := Spec{Kind: KindCronRun, Cron: &protocol.CronTask{
		Type: "url", URL: srv.URL, AllowPrivate: true,
	}}
	if err := execute(context.Background(), childSpec{JobID: "j1", Spec: spec}, noReport, io.Discard); err != nil {
		t.Fatalf("typed cron run failed: %v", err)
	}
}

// TestSpecValidationAndWireCarryTheType: the queue persists the typed payload
// in spec_json, and the agent gets it back as protocol.JobRun.Cron.
func TestSpecValidationAndWireCarryTheType(t *testing.T) {
	spec := Spec{Kind: KindCronRun, Cron: &protocol.CronTask{Type: "url", URL: "https://example.com/"}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("typed spec rejected: %v", err)
	}
	bad := Spec{Kind: KindCronRun, Cron: &protocol.CronTask{Type: "shell"}, Command: []string{"/bin/true"}}
	if err := bad.Validate(); err == nil {
		t.Fatal("a shell payload with a cron type was accepted")
	}
	run := wireRun(Job{ID: "j1", Kind: KindCronRun,
		SpecJSON: `{"type":"url","url":"https://example.com/","expect_status":204}`})
	if run.Cron == nil || run.Cron.URL != "https://example.com/" || run.Cron.ExpectStatus != 204 {
		t.Fatalf("wire cron = %+v", run.Cron)
	}
}

// TestBackupTaskWritesAnInspectableArchive: the artifact must be a real tar.gz
// containing the tree under relative names.
func TestBackupTaskWritesAnInspectableArchive(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "site")
	dest := filepath.Join(base, "backups")
	if err := os.MkdirAll(filepath.Join(src, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "assets", "app.js"), []byte("let x=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := protocol.CronTask{Type: "backup", Source: src, Dest: dest, Keep: 3}
	if err := runBackupTask(context.Background(), c, noReport, io.Discard); err != nil {
		t.Fatalf("backup: %v", err)
	}
	archives, err := filepath.Glob(filepath.Join(dest, "*.tar.gz"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("archives = %v err=%v", archives, err)
	}
	names := tarNames(t, archives[0])
	for _, want := range []string{"index.html", "assets/", "assets/app.js"} {
		if !names[want] {
			t.Fatalf("archive is missing %q: %v", want, names)
		}
	}
}

func tarNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	out := map[string]bool{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		out[hdr.Name] = true
	}
	return out
}

// TestRetentionKeepsNewestAndLeavesStrangers: a shared destination is not a
// licence to delete someone else's file.
func TestRetentionKeepsNewestAndLeavesStrangers(t *testing.T) {
	dest := t.TempDir()
	names := []string{
		"site-20260101T000000Z.tar.gz",
		"site-20260102T000000Z.tar.gz",
		"site-20260103T000000Z.tar.gz",
		"other-20260101T000000Z.tar.gz",
		"site-notes.txt",
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dest, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := pruneArchives(dest, "site", 2, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	got := listNames(t, dest)
	want := []string{
		"other-20260101T000000Z.tar.gz",
		"site-20260102T000000Z.tar.gz",
		"site-20260103T000000Z.tar.gz",
		"site-notes.txt",
	}
	if len(got) != len(want) {
		t.Fatalf("left = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("left = %v, want %v", got, want)
		}
	}
}

func listNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestLogTaskDeletesOnlyOldMatchingFiles(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old.log")
	fresh := filepath.Join(root, "fresh.log")
	other := filepath.Join(root, "old.txt")
	for _, path := range []string{old, fresh, other} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().AddDate(0, 0, -40)
	for _, path := range []string{old, other} {
		if err := os.Chtimes(path, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	c := protocol.CronTask{Type: "log", Path: root, Pattern: "*.log",
		OlderThanDays: 30, LogRoots: []string{root}}
	if err := runLogTask(context.Background(), c, noReport, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old.log still exists: %v", err)
	}
	for _, path := range []string{fresh, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was removed: %v", filepath.Base(path), err)
		}
	}
}

func TestLogTaskRespectsRecursiveFlag(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(sub, "old.log")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().AddDate(0, 0, -10)
	if err := os.Chtimes(old, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	c := protocol.CronTask{Type: "log", Path: root, Pattern: "*.log",
		OlderThanDays: 5, LogRoots: []string{root}}
	if err := runLogTask(context.Background(), c, noReport, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("non-recursive run touched a subdirectory file: %v", err)
	}
	c.Recursive = true
	if err := runLogTask(context.Background(), c, noReport, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("recursive run left the old file: %v", err)
	}
}
