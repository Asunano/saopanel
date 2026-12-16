//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || solaris

package store

// Cross-process migration lock (P8-6). SQLite serialises write transactions,
// but a first boot reads schema_migrations and only then runs DDL in a
// deferred transaction: two processes can both decide a migration is pending
// and race the same CREATE/ALTER/INSERT. The flock is held across the whole
// open sequence (pragma setup, schema check, migrations), so the loser waits
// and then sees the set the winner committed.
//
// flock belongs to the open file description, not the process, so two Open
// calls in one test process exclude each other exactly like two processes.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const migrateLockPoll = 50 * time.Millisecond

type migrateLock struct{ f *os.File }

func acquireMigrateLock(ctx context.Context, path string) (*migrateLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return &migrateLock{f: f}, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			_ = f.Close()
			return nil, fmt.Errorf("flock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(migrateLockPoll):
		}
	}
}

func (l *migrateLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = unix.Flock(int(l.f.Fd()), unix.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
