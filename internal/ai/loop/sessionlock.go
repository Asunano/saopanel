package loop

// One executor per conversation.
//
// The store's mutex only protects the map; the *Session fields are rewritten by
// the loop (Messages, Pending, Batch, CardSeq, Deadline) and a second request
// for the same session would interleave them. Worse, a double click on 批准 or a
// retried /approve made two requests execute the same approval: the second saw
// "already approved" and ran the tool again, writing a second tool result for
// one tool_call_id, which the next provider request rejects (C-1).
//
// The lock lives on the Runner, not on the Session: sessions are evicted by TTL
// and LRU, and a mutex whose owner disappears must not take a conversation with
// it.

import (
	"context"
	"sync"
)

// sessionLock is one conversation's execution mutex plus a reference count, so
// the map can drop it once nobody is waiting (a plain sync.Map entry would leak
// one mutex per session id for the lifetime of the process).
type sessionLock struct {
	mu   sync.Mutex
	refs int
}

// TryLockSession reserves the conversation for one request. The caller must
// call release when the turn (or the resume) is over. It is exported so the
// HTTP layer can answer 409 turn_in_progress before the SSE stream opens.
func (r *Runner) TryLockSession(sessionID string) (func(), bool) {
	if sessionID == "" {
		return func() {}, true
	}
	r.lockMu.Lock()
	if r.locks == nil {
		r.locks = make(map[string]*sessionLock)
	}
	l := r.locks[sessionID]
	if l == nil {
		l = &sessionLock{}
		r.locks[sessionID] = l
	}
	l.refs++
	r.lockMu.Unlock()

	if !l.mu.TryLock() {
		r.releaseSessionRef(sessionID, l)
		return nil, false
	}
	return func() {
		l.mu.Unlock()
		r.releaseSessionRef(sessionID, l)
	}, true
}

func (r *Runner) releaseSessionRef(sessionID string, l *sessionLock) {
	r.lockMu.Lock()
	defer r.lockMu.Unlock()
	l.refs--
	if l.refs <= 0 {
		// Nobody holds or waits on this pointer any more, so deleting it cannot
		// hand a second executor a fresh mutex while one is still running.
		delete(r.locks, sessionID)
	}
}

// acquireSession takes the execution lock unless the caller already holds it.
// The HTTP layer pre-locks (to answer 409 before opening the stream) and marks
// the request context, so the loop must not try to take the same lock twice.
func (r *Runner) acquireSession(ctx context.Context, sessionID string) (func(), error) {
	if heldSessionLock(ctx) == sessionID {
		return func() {}, nil
	}
	release, ok := r.TryLockSession(sessionID)
	if !ok {
		return nil, coded(CodeTurnInProgress,
			"this conversation is still answering the previous message; wait for it to finish")
	}
	return release, nil
}

// sessionLockKey carries the id whose lock the caller already holds.
type sessionLockKey struct{}

// WithHeldSessionLock marks ctx as already holding sessionID's execution lock.
// It is the module's way of saying "I took the lock to answer 409 before the
// stream opened; do not take it again".
func WithHeldSessionLock(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionLockKey{}, sessionID)
}

func heldSessionLock(ctx context.Context) string {
	id, _ := ctx.Value(sessionLockKey{}).(string)
	return id
}
