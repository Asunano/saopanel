package loop

// Session state, in memory, keyed by session id (08 §6 ③: no long-term memory
// this milestone).
//
// In memory on purpose: a turn is a few seconds of state, a restart may forget
// it, and SQLite is busy being the panel's source of truth. The TTL is what
// keeps the map from growing: a session nobody resumes is dropped after 10
// minutes, and an approval that outlives it is dead anyway (approvals expire in
// five).

import (
	"sync"
	"time"

	"saopanel/internal/ai/client"
)

// DefaultTTL forgets a conversation that nobody continues.
const DefaultTTL = 10 * time.Minute

// Pending is the tool call waiting for a human decision.
type Pending struct {
	ApprovalID string
	// Nonce is the single-use approval nonce. It stays server-side: the browser
	// gets the id, never the bearer token.
	Nonce  string
	CallID string
	Tool   string
	Args   []byte
}

// Session is one conversation.
type Session struct {
	ID       string
	Messages []client.Message
	Model    string
	// CallsThisTurn and CallsTotal are the two tool budgets.
	CallsThisTurn int
	CallsTotal    int
	Tokens        int
	ApprovalIDs   []string
	Pending       *Pending
	// Deadline bounds one turn. Approval waiting does not count, so it is reset
	// when the human answers.
	Deadline  time.Time
	Updated   time.Time
	CreatedAt time.Time
}

// MaxSessions bounds the map. A panel with one operator rarely has more than a
// couple of tabs open; a thousand half-finished conversations would be a leak
// with a friendly name.
const MaxSessions = 100

// Store is a TTL map. It is safe for concurrent use: two browser tabs can drive
// two sessions, and the sweep and the request path touch the same map.
type Store struct {
	mu    sync.Mutex
	items map[string]*Session
	ttl   time.Duration
	now   func() time.Time
}

// NewStore builds a store with the given TTL (0 → DefaultTTL).
func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Store{items: map[string]*Session{}, ttl: ttl, now: time.Now}
}

// Get returns the session, dropping it when it has expired.
func (s *Store) Get(id string) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.items[id]
	if !ok {
		return nil, false
	}
	if s.expiredLocked(sess) {
		delete(s.items, id)
		return nil, false
	}
	return sess, true
}

// Create registers a new session. At the cap it first drops expired entries,
// then the least recently used one: no background goroutine, and a new turn
// never fails because of bookkeeping.
func (s *Store) Create(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	s.evictLocked()
	now := s.now()
	sess := &Session{ID: id, CreatedAt: now, Updated: now, Deadline: now.Add(DefaultTTL)}
	s.items[id] = sess
	return sess
}

// Put stores the session and refreshes its timestamp.
func (s *Store) Put(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.Updated = s.now()
	s.items[sess.ID] = sess
}

// FindByApproval returns the session waiting on one approval.
func (s *Store) FindByApproval(approvalID string) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.items {
		if s.expiredLocked(sess) {
			continue
		}
		if sess.Pending != nil && sess.Pending.ApprovalID == approvalID {
			return sess, true
		}
	}
	return nil, false
}

// Len reports how many live sessions are held (diagnostics and tests).
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sess := range s.items {
		if !s.expiredLocked(sess) {
			n++
		}
	}
	return n
}

// sweepLocked drops expired sessions; the caller holds the lock.
func (s *Store) sweepLocked() int {
	n := 0
	for id, sess := range s.items {
		if s.expiredLocked(sess) {
			delete(s.items, id)
			n++
		}
	}
	return n
}

// evictLocked removes the least recently used session while over the cap.
func (s *Store) evictLocked() {
	for len(s.items) >= MaxSessions {
		oldest, found := "", true
		var at time.Time
		for id, sess := range s.items {
			if found || sess.Updated.Before(at) {
				oldest, at, found = id, sess.Updated, false
			}
		}
		if oldest == "" {
			return
		}
		delete(s.items, oldest)
	}
}

// Sweep drops expired sessions and returns how many went.
func (s *Store) Sweep() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sweepLocked()
}

func (s *Store) expiredLocked(sess *Session) bool {
	return s.now().Sub(sess.Updated) > s.ttl
}

// forget drops a session by id (after a fatal turn error).
func (s *Store) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
}
