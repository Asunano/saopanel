package process

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBuildSystemdArgsCarriesTheEnvelope(t *testing.T) {
	req := Request{
		Unit: "saopanel-job-abc", Slice: "saopanel-jobs",
		Path: "/usr/local/bin/saopanel", Args: []string{"job", "--spec", "/tmp/s.json"},
		Limits: DefaultLimits(),
	}
	args := strings.Join(buildSystemdArgs(req), " ")
	for _, want := range []string{
		"--scope", "--quiet", "--unit=saopanel-job-abc", "--slice=saopanel-jobs",
		"MemoryMax=256M", "CPUQuota=50%", "IOWeight=50", "--nice=10", "RuntimeMaxSec=7200s",
		"-- /usr/local/bin/saopanel job --spec /tmp/s.json",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("args missing %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "sh -c") {
		t.Fatal("args must never contain a shell")
	}
}

func degradedRunner() *Runner {
	off := false
	return New(Options{Systemd: &off})
}

func TestDegradedRunnerRunsAndTerminates(t *testing.T) {
	r := degradedRunner()
	h, err := r.Start(context.Background(), Request{
		Path: "/bin/sleep", Args: []string{"30"}, Limits: DefaultLimits(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.Isolation != IsolationDegraded {
		t.Fatalf("isolation = %q", h.Isolation)
	}
	code := make(chan int, 1)
	go func() { c, _ := h.Wait(); code <- c }()

	h.Terminate(200 * time.Millisecond)
	select {
	case c := <-code:
		if c != 143 && c != 137 {
			t.Fatalf("exit = %d, want 143 (TERM) or 137 (KILL)", c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit after Terminate")
	}
}

func TestRunnerReportsExitCode(t *testing.T) {
	r := degradedRunner()
	h, err := r.Start(context.Background(), Request{Path: "/bin/false"})
	if err != nil {
		t.Fatal(err)
	}
	if code, err := h.Wait(); err != nil || code != 1 {
		t.Fatalf("code=%d err=%v, want 1/nil", code, err)
	}
}

func TestRunnerRejectsEmptyPath(t *testing.T) {
	if _, err := degradedRunner().Start(context.Background(), Request{}); err == nil {
		t.Fatal("empty path accepted")
	}
}

func TestNewDetectsSystemdFromTheManagerDirectory(t *testing.T) {
	on := New(Options{
		LookPath:    func(string) (string, error) { return "/usr/bin/systemd-run", nil },
		Stat:        func(string) (os.FileInfo, error) { return nil, nil },
		ProbeScopes: func() bool { return true },
	})
	if !on.Systemd() {
		t.Fatal("systemd should be detected when /run/systemd/system exists")
	}
	off := New(Options{
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Stat:     func(string) (os.FileInfo, error) { return nil, nil },
	})
	if off.Systemd() {
		t.Fatal("systemd must not be detected without systemd-run")
	}
}
