package agentcore

import (
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Memory budget for the agent (05 §M0-5). These are not tuning knobs for
// throughput; they exist so one agent on a 1C1G box never competes with the
// workloads it is supposed to supervise.
const (
	// defaultRSSLimit is the threshold above which a collection is worth it.
	// Below it, FreeOSMemory would only cost CPU without shrinking anything.
	defaultRSSLimit = 7 << 20
	// minReleaseGap keeps the reclaimer off the hot path: at most one forced
	// collection every five minutes.
	minReleaseGap = 5 * time.Minute
	// tinyIdleRelease is the Tiny-profile rule: after ten minutes without a
	// tool call, hand the heap back to the kernel even under the threshold.
	tinyIdleRelease = 10 * time.Minute
)

// memGuard decides when to call debug.FreeOSMemory.
//
// The M0-3 implementation called it on every heartbeat, which worked but was
// wasteful: a forced collection every 10s on a process that allocates ~1KB/s.
// The RSS promise only needs the *ceiling* enforced, so the guard reads its own
// resident set (one line of /proc/self/statm, no fork) and acts only when the
// process is actually over budget.
type memGuard struct {
	now   func() time.Time
	rss   func() int64
	limit int64
	gap   time.Duration

	mu          sync.Mutex
	idleAfter   time.Duration // 0 disables the idle rule
	lastRelease time.Time
	lastActive  time.Time
	released    int
}

func newMemGuard(tiny bool) *memGuard {
	g := &memGuard{
		now:   time.Now,
		rss:   selfRSS,
		limit: defaultRSSLimit,
		gap:   minReleaseGap,
	}
	if tiny {
		g.idleAfter = tinyIdleRelease
	}
	return g
}

// setTiny switches the idle-release rule when a handshake changes the profile.
func (g *memGuard) setTiny(tiny bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if tiny {
		g.idleAfter = tinyIdleRelease
	} else {
		g.idleAfter = 0
	}
}

// isTiny reports whether the Tiny idle-release rule is active (tests/logs).
func (g *memGuard) isTiny() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.idleAfter > 0
}

// touch records real work (a tool call). Heartbeats deliberately do not count:
// a quiet node is idle even though it is still talking to the panel.
func (g *memGuard) touch() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastActive = g.now()
}

// afterHeartbeat runs the budget check. It is a no-op unless the process is
// over the limit (or Tiny-idle), so the steady state costs one read of statm
// per heartbeat.
func (g *memGuard) afterHeartbeat() (released bool, rss int64) {
	if g == nil {
		return false, 0
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.lastRelease.IsZero() && now.Sub(g.lastRelease) < g.gap {
		return false, 0
	}

	rss = g.rss()
	over := rss > g.limit
	idle := g.idleAfter > 0 && !g.lastActive.IsZero() && now.Sub(g.lastActive) > g.idleAfter
	if !over && !idle {
		return false, rss
	}

	debug.FreeOSMemory()
	g.lastRelease = now
	g.released++
	return true, rss
}

// selfRSS reads the resident set size from /proc/self/statm. Field 2 is the
// resident page count; multiplying by the page size gives bytes.
func selfRSS() int64 {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || pages < 0 {
		return 0
	}
	return pages * int64(os.Getpagesize())
}
