//go:build linux

package process

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestApplyLimitsSetsNiceOnEveryThread pins the NPTL detail that broke the
// first degraded-mode run: one setpriority(…, 0, …) call only changed the
// thread it ran on, so /proc/<pid>/stat still reported the parent's nice.
func TestApplyLimitsSetsNiceOnEveryThread(t *testing.T) {
	const want = 7
	cur, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0)
	if err != nil {
		t.Fatalf("getpriority: %v", err)
	}
	if cur > want {
		t.Skipf("current nice %d > %d: raising priority needs CAP_SYS_NICE", cur, want)
	}
	t.Cleanup(func() { _ = setNiceAllThreads(cur) })

	if err := ApplyLimits(0, want); err != nil {
		t.Fatalf("apply limits: %v", err)
	}
	tids, err := filepath.Glob("/proc/self/task/*")
	if err != nil || len(tids) == 0 {
		t.Fatalf("no threads found: %v", err)
	}
	for _, dir := range tids {
		raw, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue // thread exited between glob and read
		}
		// The comm field can contain spaces and parentheses; everything after
		// the last ')' is space-separated and starts at field 3 (state).
		i := strings.LastIndexByte(string(raw), ')')
		if i < 0 {
			continue
		}
		fields := strings.Fields(string(raw)[i+1:])
		if len(fields) < 17 {
			continue
		}
		nice, _ := strconv.Atoi(fields[16]) // stat field 19
		if nice != want {
			t.Errorf("tid %s nice = %d, want %d", filepath.Base(dir), nice, want)
		}
	}
}

func TestApplyLimitsCapsFileDescriptors(t *testing.T) {
	if err := ApplyLimits(0, 0); err != nil {
		t.Fatalf("apply limits: %v", err)
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		t.Fatalf("getrlimit: %v", err)
	}
	if rl.Cur != 1024 {
		t.Errorf("RLIMIT_NOFILE soft = %d, want 1024", rl.Cur)
	}
}
