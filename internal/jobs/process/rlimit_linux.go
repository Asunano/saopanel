//go:build linux

package process

import (
	"os"
	"strconv"
	"syscall"
	"time"
)

// ApplyLimits sets the rlimits the degraded path can still enforce, plus the
// job's nice value.
//
// RLIMIT_AS is deliberately not set: the Go runtime reserves address space far
// beyond its heap, so a 256MB address-space cap kills the job at startup rather
// than at 256MB of use. Without cgroups, CPU time and file descriptors are the
// limits that fail honestly; memory is guarded by the job's own streaming
// design and by the panel's watchdog.
// nofileLimit is the job's descriptor ceiling. It matches the panel unit's
// LimitNOFILE so a job can open as many files as the panel itself.
const nofileLimit = 8192

func ApplyLimits(runtimeMax time.Duration, nice int) error {
	if nice != 0 {
		if err := setNiceAllThreads(nice); err != nil {
			return err
		}
	}
	if runtimeMax > 0 {
		sec := uint64(runtimeMax / time.Second)
		if err := syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: sec, Max: sec + 5}); err != nil {
			return err
		}
	}
	// 8192, not 1024: a scan job legitimately walks trees with many open
	// descriptors, and the panel's own soft limit is 8192 (deploy/systemd).
	// A lower cap would make "scan 5000 files" fail before it read anything.
	_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: nofileLimit, Max: nofileLimit})
	return nil
}

// setNiceAllThreads applies the nice value to every thread. On Linux nice is a
// per-thread attribute (NPTL), and setpriority(PRIO_PROCESS, 0, …) only touches
// the thread it happens to run on — so a single call would leave the Go
// scheduler's other Ms at the parent's priority and /proc/<pid>/stat at 0.
// Threads the runtime creates later inherit from the M that spawns them, which
// is already at the target value.
func setNiceAllThreads(nice int) error {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return syscall.Setpriority(syscall.PRIO_PROCESS, os.Getpid(), nice)
	}
	var firstErr error
	for _, e := range entries {
		tid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, tid, nice); err != nil && err != syscall.ESRCH {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
