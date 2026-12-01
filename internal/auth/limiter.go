package auth

import (
	"sync"
	"time"
)

// Login throttling, per 01 §3.3: 10 attempts/minute per IP, and five failures
// inside five minutes lock that IP for five minutes (security.login_lock_minutes
// may raise or lower it within 1–60 minutes).
//
// State is in memory on purpose: a panel restart clearing the lockout is
// acceptable, a write to SQLite on every failed login is not.
const (
	loginPerMinute = 10
	failWindow     = 5 * time.Minute
	failThreshold  = 5
	defaultLockout = 5 * time.Minute
	// probePerMinute is the budget for unmatched paths. It is far looser than
	// the login budget on purpose: a normal browser produces a handful of 404s
	// (favicon, source map, a mistyped bookmark), a scanner produces hundreds.
	// Same limit for every path, so "404 then 429" tells a probe nothing about
	// whether it found the entrance.
	probePerMinute = 120
)

// Limiter is a small per-IP bucket. It is safe for concurrent use.
type Limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	lockout time.Duration
	byIP    map[string]*ipState
}

type ipState struct {
	hits        []time.Time
	probes      []time.Time
	fails       []time.Time
	lockedUntil time.Time
	lastSeen    time.Time
}

// LimiterOption customises one process-wide limiter.
type LimiterOption func(*Limiter)

// WithLockout overrides the default five-minute lockout. Values <= 0 keep the
// default so a bad config cannot accidentally disable the lock.
func WithLockout(d time.Duration) LimiterOption {
	return func(l *Limiter) {
		if d > 0 {
			l.lockout = d
		}
	}
}

// NewLimiter returns an empty limiter.
func NewLimiter(opts ...LimiterOption) *Limiter {
	l := &Limiter{now: time.Now, lockout: defaultLockout, byIP: make(map[string]*ipState)}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Allow reports whether this IP may attempt a login now.
func (l *Limiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	s := l.state(ip, now)
	if now.Before(s.lockedUntil) {
		return false
	}
	s.hits = pruneBefore(s.hits, now.Add(-time.Minute))
	if len(s.hits) >= loginPerMinute {
		return false
	}
	s.hits = append(s.hits, now)
	return true
}

// Fail records a failed attempt and locks the IP when the threshold is hit.
func (l *Limiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	s := l.state(ip, now)
	s.fails = pruneBefore(s.fails, now.Add(-failWindow))
	s.fails = append(s.fails, now)
	if len(s.fails) >= failThreshold {
		s.lockedUntil = now.Add(l.lockout)
		s.fails = nil
	}
}

// Probe records a request for a path that does not exist. It returns false
// once the per-minute budget is spent; callers then answer 429 instead of 404
// (06 §3.2.1 "未命中路径 404 + 同样限流").
func (l *Limiter) Probe(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	s := l.state(ip, now)
	s.probes = pruneBefore(s.probes, now.Add(-time.Minute))
	if len(s.probes) >= probePerMinute {
		return false
	}
	s.probes = append(s.probes, now)
	return true
}

// Succeed clears the failure history after a correct password.
func (l *Limiter) Succeed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	s := l.state(ip, now)
	s.fails = nil
	s.probes = nil
	s.lockedUntil = time.Time{}
}

// state returns the bucket for ip, creating it and pruning the map when it has
// grown beyond anything a real deployment produces.
func (l *Limiter) state(ip string, now time.Time) *ipState {
	s, ok := l.byIP[ip]
	if !ok {
		if len(l.byIP) > 4096 {
			for k, v := range l.byIP {
				if now.Sub(v.lastSeen) > 15*time.Minute {
					delete(l.byIP, k)
				}
			}
		}
		s = &ipState{}
		l.byIP[ip] = s
	}
	s.lastSeen = now
	return s
}

func pruneBefore(ts []time.Time, cutoff time.Time) []time.Time {
	keep := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	return keep
}
