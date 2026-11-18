package auth

import (
	"sync"
	"time"
)

// Login throttling, per 01 §3.3: 10 attempts/minute per IP, and five failures
// inside five minutes lock that IP for ten minutes.
//
// State is in memory on purpose: a panel restart clearing the lockout is
// acceptable, a write to SQLite on every failed login is not.
const (
	loginPerMinute  = 10
	failWindow      = 5 * time.Minute
	failThreshold   = 5
	lockoutDuration = 10 * time.Minute
)

// Limiter is a small per-IP bucket. It is safe for concurrent use.
type Limiter struct {
	mu   sync.Mutex
	now  func() time.Time
	byIP map[string]*ipState
}

type ipState struct {
	hits        []time.Time
	fails       []time.Time
	lockedUntil time.Time
	lastSeen    time.Time
}

// NewLimiter returns an empty limiter.
func NewLimiter() *Limiter {
	return &Limiter{now: time.Now, byIP: make(map[string]*ipState)}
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
		s.lockedUntil = now.Add(lockoutDuration)
		s.fails = nil
	}
}

// Succeed clears the failure history after a correct password.
func (l *Limiter) Succeed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	s := l.state(ip, now)
	s.fails = nil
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
