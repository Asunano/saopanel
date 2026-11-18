package policy

import (
	"sync"
	"time"
)

// defaultMountTTL is the mount-table cache lifetime (01 §7.3). Reading
// /proc/self/mountinfo on every decision costs a syscall and an allocation per
// call; one second is short enough that an install script's fresh mount is
// visible before the next human action, and long enough that a file-listing
// loop does not re-parse the table for every entry.
const defaultMountTTL = time.Second

// mountCache memoises the parsed mount table. It is the only mutable state on
// the decision path, hence the mutex: Decide is called concurrently by the API.
//
// Failure policy: if the table cannot be read, the last good snapshot is kept.
// An unreadable mountinfo must never silently widen the allowlist.
type mountCache struct {
	path string
	ttl  time.Duration
	now  func() time.Time

	mu  sync.Mutex
	at  time.Time
	pts []string
	err error
	set bool
}

func newMountCache(path string, ttl time.Duration, now func() time.Time) *mountCache {
	if ttl <= 0 {
		ttl = defaultMountTTL
	}
	return &mountCache{path: path, ttl: ttl, now: now}
}

// points returns the mount points, re-reading at most once per ttl.
func (c *mountCache) points() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if c.set && now.Sub(c.at) < c.ttl {
		return c.pts
	}

	pts, err := readMountPoints(c.path)
	if err != nil && c.set {
		// Keep the previous snapshot; only refresh the timestamp so a broken
		// /proc does not turn into a syscall storm.
		c.at, c.err = now, err
		return c.pts
	}
	c.at, c.pts, c.err, c.set = now, pts, err, true
	return c.pts
}

// reload forces a read and reports the error. Used after a mount changes under
// a running panel (install scripts, tests).
func (c *mountCache) reload() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pts, err := readMountPoints(c.path)
	c.at, c.set = c.now(), true
	if err != nil {
		c.err = err
		return err
	}
	c.pts, c.err = pts, nil
	return nil
}
