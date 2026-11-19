package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/jobs/process"
)

func TestBackupCopiesFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	body := bytes.Repeat([]byte("saopanel"), 128*1024) // 1MB
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out.bin")
	var last int
	if err := backup(context.Background(), src, dst, func(p int, _ string) { last = p }, os.Stderr); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("copy differs: %d vs %d bytes", len(got), len(body))
	}
	if last != 100 {
		t.Fatalf("final progress = %d, want 100", last)
	}
}

func TestBackupCopiesTree(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(src, "a", "b"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.txt", "a/two.txt", "a/b/three.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(dir, "dst")
	if err := backup(context.Background(), src, dst, func(int, string) {}, os.Stderr); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.txt", "a/two.txt", "a/b/three.txt"} {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestProbeStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	err := probe(ctx, 10, func(int, string) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
}

func TestReporterThrottlesByPercentAndTime(t *testing.T) {
	clock := time.Unix(1000, 0)
	var wrote []int
	r := newReporter(func(p int, _ string) { wrote = append(wrote, p) })
	r.now = func() time.Time { return clock }

	r.Report(0, "")
	r.Report(1, "") // 1% is inside 5 points and inside 10s → dropped
	r.Report(5, "") // 5 points → written
	r.Report(9, "") // dropped
	clock = clock.Add(11 * time.Second)
	r.Report(10, "")  // time window → written
	r.Report(100, "") // always written

	want := []int{0, 5, 10, 100}
	if len(wrote) != len(want) {
		t.Fatalf("wrote %v, want %v", wrote, want)
	}
	for i := range want {
		if wrote[i] != want[i] {
			t.Fatalf("wrote %v, want %v", wrote, want)
		}
	}
}

func TestLogRotationKeepsThreeFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "job.log")
	w, err := OpenLog(path, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	chunk := bytes.Repeat([]byte("x"), 40)
	for i := 0; i < 12; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatal("a fourth file exists; keep=3 must cap the set")
	}
	for _, p := range []string{path, path + ".1", path + ".2"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if info.Size() > 100 {
			t.Fatalf("%s is %d bytes, over the 100-byte test limit", p, info.Size())
		}
	}
}

// TestScanHandlesFiveThousandFiles pins the descriptor ceiling: the degraded
// path used to cap RLIMIT_NOFILE at 1024, which is reachable for a real tree.
// Holding 5000 descriptors open while the scan walks the same tree fails
// outright under the old limit and passes under the 8192 one.
func TestScanHandlesFiveThousandFiles(t *testing.T) {
	if err := process.ApplyLimits(0, 0); err != nil {
		t.Fatalf("apply limits: %v", err)
	}
	root := t.TempDir()
	open := make([]*os.File, 0, 5000)
	for i := 0; i < 5000; i++ {
		p := filepath.Join(root, fmt.Sprintf("f%04d.txt", i))
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		open = append(open, f)
	}
	defer func() {
		for _, f := range open {
			f.Close()
		}
	}()

	var msg string
	err := scan(context.Background(), root, func(_ int, m string) {
		if m != "" {
			msg = m
		}
	}, io.Discard)
	if err != nil {
		t.Fatalf("scan with 5000 open descriptors: %v", err)
	}
	if !strings.Contains(msg, "5000 files") {
		t.Fatalf("final message = %q, want 5000 files", msg)
	}
}
