package auth

// A password that is correct but incomplete (2FA is on) must not create a
// session. The server hands back a short-lived challenge instead; the second
// request carries only that challenge and the one-time code. Challenges live
// in memory on purpose: a restart cancels every half-finished login, which is
// safer than persisting a bearer value for the second factor.

import (
	"sync"
	"time"
)

const (
	challengeTTL         = 5 * time.Minute
	challengeMaxAttempts = 5
)

type pendingLogin struct {
	userID   int64
	username string
	ip       string
	expires  time.Time
	attempts int
}

type challengeStore struct {
	mu     sync.Mutex
	byHash map[string]*pendingLogin
}

func newChallengeStore() *challengeStore {
	return &challengeStore{byHash: map[string]*pendingLogin{}}
}

func (c *challengeStore) issue(userID int64, username, ip string, now time.Time) (string, time.Time, error) {
	token, err := newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	expires := now.Add(challengeTTL)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	c.byHash[hashToken(token)] = &pendingLogin{
		userID:   userID,
		username: username,
		ip:       ip,
		expires:  expires,
	}
	return token, expires, nil
}

// get returns a copy, so the caller never races another request mutating the
// entry while it verifies a code.
func (c *challengeStore) get(token, ip string, now time.Time) (pendingLogin, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := hashToken(token)
	p, ok := c.byHash[key]
	if !ok {
		return pendingLogin{}, false
	}
	if !now.Before(p.expires) || p.attempts >= challengeMaxAttempts {
		delete(c.byHash, key)
		return pendingLogin{}, false
	}
	// Binding to the address that proved the password stops a leaked challenge
	// from being completed from a different network. A reverse proxy must pass
	// the real client address, which the panel already requires for the limiter.
	if p.ip != ip {
		return pendingLogin{}, false
	}
	return *p, true
}

func (c *challengeStore) fail(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := hashToken(token)
	p, ok := c.byHash[key]
	if !ok {
		return
	}
	p.attempts++
	if p.attempts >= challengeMaxAttempts {
		delete(c.byHash, key)
	}
}

func (c *challengeStore) drop(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byHash, hashToken(token))
}

func (c *challengeStore) pruneLocked(now time.Time) {
	if len(c.byHash) < 4096 {
		return
	}
	for key, p := range c.byHash {
		if !now.Before(p.expires) {
			delete(c.byHash, key)
		}
	}
}
