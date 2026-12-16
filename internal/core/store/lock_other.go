//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || solaris)

package store

// Portable fallback for platforms without flock. An O_EXCL lock file is not
// released by the OS on crash, so a lock older than migrateLockStale is
// treated as abandoned. That stale window is the price of not having flock;
// Linux, the deployment target, uses lock_unix.go instead.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	migrateLockPoll  = 50 * time.Millisecond
	migrateLockStale = 10 * time.Minute
)

type migrateLock struct {
	path string
	f    *os.File
}

func acquireMigrateLock(ctx context.Context, path string) (*migrateLock, error) {
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Sync()
			return &migrateLock{path: path, f: f}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil &&
			time.Since(info.ModTime()) > migrateLockStale {
			_ = os.Remove(path)
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(migrateLockPoll):
		}
	}
}

func (l *migrateLock) release() {
	if l == nil {
		return
	}
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	_ = os.Remove(l.path)
}
