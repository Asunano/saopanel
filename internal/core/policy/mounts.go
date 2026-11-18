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

// alertEvery throttles the "mount table unreadable" audit event. The table is
// re-read at most once per TTL, so without a throttle a broken /proc would
// produce one event per second forever.
const alertEvery = time.Minute

// mountCache memoises the parsed mount table. It is the only mutable state on
// the decision path, hence the mutex: Decide is called concurrently by the API.
//
// Failure policy (01 §7.3, tightened in M0-3 review):
//   - writes fail closed: an unknown mount topology must never authorise a
//     write, because a bind mount could be hiding a different tree;
//   - reads may use the last good snapshot, but every failure is reported once
//     per alertEvery so it lands in the audit trail instead of disappearing.
type mountCache struct {
	path  string
	ttl   time.Duration
	now   func() time.Time
	alert func(error)

	mu        sync.Mutex
	at        time.Time
	pts       []string
	err       error
	set       bool
	lastAlert time.Time
}

func newMountCache(path string, ttl time.Duration, now func() time.Time, alert func(error)) *mountCache {
	if ttl <= 0 {
		ttl = defaultMountTTL
	}
	return &mountCache{path: path, ttl: ttl, now: now, alert: alert}
}

// points returns the mount points, re-reading at most once per ttl. Callers
// that must distinguish "no mounts" from "table unreadable" use pointsWithErr.
func (c *mountCache) points() []string {
	pts, _ := c.pointsWithErr()
	return pts
}

// pointsWithErr returns the table plus the error of the most recent read. On
// failure the previous snapshot is still returned: reads degrade, writes do
// not.
func (c *mountCache) pointsWithErr() ([]string, error) {
	var alert error

	c.mu.Lock()
	now := c.now()
	if c.set && now.Sub(c.at) < c.ttl {
		pts, err := c.pts, c.err
		c.mu.Unlock()
		return pts, err
	}

	pts, err := readMountPoints(c.path)
	if err != nil && c.set {
		// Keep the previous snapshot; only refresh the timestamp so a broken
		// /proc does not turn into a syscall storm.
		c.at, c.err = now, err
		if c.staleAlertLocked(now) {
			alert = err
		}
	} else {
		c.at, c.pts, c.err, c.set = now, pts, err, true
		if err != nil && c.staleAlertLocked(now) {
			alert = err
		}
	}
	out, outErr := c.pts, c.err
	c.mu.Unlock()

	// Called outside the lock: an alert sink may read the policy back.
	if alert != nil && c.alert != nil {
		c.alert(alert)
	}
	return out, outErr
}

// staleAlertLocked reports whether the audit event should fire now.
func (c *mountCache) staleAlertLocked(now time.Time) bool {
	if c.alert == nil {
		return false
	}
	if !c.lastAlert.IsZero() && now.Sub(c.lastAlert) < alertEvery {
		return false
	}
	c.lastAlert = now
	return true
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
