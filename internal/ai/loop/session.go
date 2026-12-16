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
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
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
	CardID string
	Tool   string
	Args   []byte
	// Node pins the approved call to the node it was proposed for. Resume
	// rebinds this value to the context, so approving never falls back to a
	// different node that happened to connect in the meantime.
	Node string
}

// PendingInfo is the read-only snapshot the HTTP layer needs to reopen a
// conversation that is waiting for a human. It carries no nonce: the nonce is
// the bearer of an approval and never leaves the server.
type PendingInfo struct {
	ApprovalID string
	Tool       string
	Args       []byte
	CardID     string
	CallID     string
	Node       string
	// ExpiresAt is the approval row's window (Unix milliseconds), so the
	// browser can show how long the decision stays available.
	ExpiresAt int64
}

// TurnAttachment is one chat attachment available to the current turn. It is a
// reference, not content: the path lives on the node the conversation is pinned
// to, and a file tool reads it there.
type TurnAttachment struct {
	ID   string
	Node string
	Name string
	Mime string
	Path string
	Size int64
}

// Grant is a turn-scoped plan authorization. The human approved one plan for
// the rest of this turn; the loop still mints and consumes one approval per
// call so the agent/invoke protocol keeps its one-call-one-nonce invariant.
type Grant struct {
	PlanID    string
	Owners    map[string]bool
	Remaining int
	Expires   time.Time
}

// Session is one conversation.
type Session struct {
	ID       string
	Messages []client.Message
	Model    string
	// CallsThisTurn and CallsTotal are the two tool budgets. ExtraTurnCalls is
	// granted by the explicit ai.request_more_calls tool and applies only to
	// this turn.
	CallsThisTurn  int
	CallsTotal     int
	ExtraTurnCalls int
	// CardSeq names the browser card independently of the model's call id:
	// two calls may share "call_1" and still be two different cards.
	CardSeq int
	// CardEpoch is minted once per session and keeps card ids unique across the
	// whole conversation, not just inside this in-memory session. Without it a
	// rebuilt session restarts at card_1 and the transcript's first matching
	// card absorbs a later call's result (TR-1). The browser treats the id as
	// an opaque string, so the wire protocol does not change.
	CardEpoch   string
	Tokens      int
	ApprovalIDs []string
	Pending     *Pending
	// Batch is the assistant message's full tool-call list while it is being
	// executed. BatchIndex is the next call to handle. It survives suspend so
	// approving one call never drops the calls after it.
	Batch      []client.ToolCall
	BatchIndex int
	// Provider and Model are the resolved provider for the current request.
	// Model is refreshed on every pick, and Provider lets the browser bind its
	// cached label to the provider instead of a stale model string.
	Provider string
	// ApprovalCommitted means the human decision was accepted by the approval
	// store. Later failures must not roll the card back to proposed.
	ApprovalCommitted bool
	ApprovalDecision  string
	// Attachments are the files the user attached to the current turn. They are
	// pinned to one node; the prompt tells the model the absolute paths.
	Attachments []TurnAttachment
	// Allowed is the tool-name set the current turn may call: the registry
	// catalogue after the skill filter. A disabled skill therefore cannot be
	// called even by a model that remembers its name from an earlier turn.
	Allowed map[string]bool
	// AccessMode is the session's mode (read|workspace|full). Empty normalizes
	// to workspace. ApprovalMode is plan|ask; empty normalizes to plan.
	AccessMode   string
	ApprovalMode string
	// Grant is the active plan authorization for this turn, cleared by a new
	// user message or a mode change.
	Grant *Grant
	// Deadline bounds one turn. Approval waiting does not count, so it is reset
	// when the human answers.
	Deadline  time.Time
	Updated   time.Time
	CreatedAt time.Time
	// FailSig, FailTool and FailStreak are the repeated-call breaker: the last
	// failing tool call's signature, its tool name, and how many model rounds
	// repeated it. Two identical failures in different rounds end the turn with
	// tool_loop_detected instead of burning the budget on the same mistake.
	// FailRound/BatchRound keep one assistant message's repeats counted once.
	FailSig    string
	FailTool   string
	FailStreak int
	FailRound  int
	BatchRound int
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
	// max is MaxSessions in production. Tests lower it to exercise the cap
	// without a hundred sessions.
	max int
	now func() time.Time
}

// NewStore builds a store with the given TTL (0 → DefaultTTL).
func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Store{items: map[string]*Session{}, ttl: ttl, max: MaxSessions, now: time.Now}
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
	sess := &Session{ID: id, CardEpoch: newCardEpoch(), CreatedAt: now, Updated: now,
		Deadline: now.Add(DefaultTTL)}
	s.items[id] = sess
	return sess
}

// newCardEpoch mints the 4-byte hex prefix that makes card ids unique across
// sessions. A failing entropy source falls back to the clock: a repeated epoch
// is a worse transcript than a slightly less random one, but a panic here would
// take the chat down.
func newCardEpoch() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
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
// SessionForApproval exposes the session id for the HTTP layer's draft writer.
// The approval id is the only key the browser sends on resume.
func (s *Store) SessionForApproval(approvalID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.items {
		if sess.Pending != nil && sess.Pending.ApprovalID == approvalID {
			return id, true
		}
	}
	return "", false
}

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

// PendingFor returns a copy of the approval one session is waiting on. The
// copy keeps the caller from reading Pending fields while the loop rewrites
// them, and the args slice is cloned for the same reason.
func (s *Store) PendingFor(sessionID string) (Pending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.items[sessionID]
	if !ok || s.expiredLocked(sess) || sess.Pending == nil {
		return Pending{}, false
	}
	p := *sess.Pending
	p.Args = append([]byte(nil), p.Args...)
	return p, true
}

// PendingForSession answers "is this conversation still waiting for a human?"
// from the loop's own state, and checks the approval row behind it: a session
// pointer can outlive the five-minute approval window, and a row another
// request already decided is no longer a pending approval. A missing session,
// a decided row or an expired one is false.
func (r *Runner) PendingForSession(ctx context.Context, sessionID string) (PendingInfo, bool) {
	if r == nil || r.store == nil || sessionID == "" {
		return PendingInfo{}, false
	}
	p, ok := r.store.PendingFor(sessionID)
	if !ok {
		return PendingInfo{}, false
	}
	a, err := r.approvals.Get(ctx, p.ApprovalID)
	if err != nil || a.Status != approval.Pending || r.now().UnixMilli() >= a.ExpiresAt {
		return PendingInfo{}, false
	}
	return PendingInfo{
		ApprovalID: p.ApprovalID, Tool: p.Tool, Args: p.Args,
		CardID: p.CardID, CallID: p.CallID, Node: p.Node,
		ExpiresAt: a.ExpiresAt,
	}, true
}

// SessionForApproval forwards the store's lookup to the HTTP layer. The
// approval id is the only key the browser sends on resume, so the handler
// needs the session behind it to reserve the session lock (409 instead of a
// second executor) and to seed the server-side draft (the approval result
// must be persisted, not only rendered).
//
// The Runner owns the store the loop works with, so the forwarder belongs
// here: without it the handler's type assertion never matched and both
// protections were silently off.
func (r *Runner) SessionForApproval(approvalID string) (string, bool) {
	if r == nil || r.store == nil {
		return "", false
	}
	return r.store.SessionForApproval(approvalID)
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
// A session waiting for a human is never LRU material: dropping it loses the
// batch behind the approval, and the human's click would answer
// approval_session_lost. When every session is waiting, the map stays over the
// cap rather than deleting work the operator can still finish.
func (s *Store) evictLocked() {
	for len(s.items) >= s.max {
		oldest := ""
		var at time.Time
		for id, sess := range s.items {
			if sess.Pending != nil {
				continue
			}
			if oldest == "" || sess.Updated.Before(at) {
				oldest, at = id, sess.Updated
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
