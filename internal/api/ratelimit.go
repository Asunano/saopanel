package api

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	requestLimitPerMinute = 300
	requestLimitBurst     = requestLimitPerMinute
	requestLimitKeys      = 8192
	requestLimitIdle      = 2 * time.Minute
)

// requestLimiter is a bounded per-IP token bucket for the whole panel. It has
// no background goroutine: cleanup runs lazily at most once a minute, and the
// map has a hard entry cap so a spoofed source-address flood cannot grow it
// without bound.
type requestLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	buckets   map[string]*requestBucket
	lastPrune time.Time
}

type requestBucket struct {
	tokens float64
	last   time.Time
	seen   time.Time
}

func newRequestLimiter() *requestLimiter {
	return &requestLimiter{now: time.Now, buckets: make(map[string]*requestBucket)}
}

// allow reports whether key may issue one more request, plus the seconds a
// caller should wait before retrying after a refusal.
func (l *requestLimiter) allow(key string) (bool, int) {
	if key == "" {
		key = "unknown"
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.pruneLocked(now)
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= requestLimitKeys {
			return false, 1
		}
		b = &requestBucket{tokens: requestLimitBurst, last: now}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(requestLimitBurst, b.tokens+elapsed*(requestLimitPerMinute/60.0))
		b.last = now
	}
	b.seen = now
	if b.tokens < 1 {
		wait := int(math.Ceil((1 - b.tokens) / (requestLimitPerMinute / 60.0)))
		if wait < 1 {
			wait = 1
		}
		return false, wait
	}
	b.tokens--
	return true, 0
}

func (l *requestLimiter) pruneLocked(now time.Time) {
	if !l.lastPrune.IsZero() && now.Sub(l.lastPrune) < time.Minute {
		return
	}
	l.lastPrune = now
	for key, b := range l.buckets {
		if now.Sub(b.seen) > requestLimitIdle {
			delete(l.buckets, key)
		}
	}
}

// rateLimitMiddleware enforces 300 requests/minute per resolved client IP.
// Health probes are exempt so a monitor cannot be locked out by the same
// address that is serving a busy browser.
func (o Options) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		if o.requestLimits == nil {
			next.ServeHTTP(w, r)
			return
		}
		ok, retry := o.requestLimits.allow(o.clientIP(r))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "rate_limited",
				"too many requests, try again later")
			return
		}
		next.ServeHTTP(w, r)
	})
}
