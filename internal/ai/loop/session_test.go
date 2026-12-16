package loop

import (
	"context"
	"errors"
	"testing"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
)

// TestSessionExpiresAfterTTL: a conversation nobody continues is dropped, which
// is what keeps the in-memory map bounded.
func TestSessionExpiresAfterTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	st := NewStore(10 * time.Minute)
	st.now = func() time.Time { return now }

	s := st.Create("s1")
	s.Messages = append(s.Messages, client.Message{Role: "user", Content: "hi"})
	st.Put(s)

	now = now.Add(9 * time.Minute)
	if _, ok := st.Get("s1"); !ok {
		t.Fatal("a session inside its TTL was dropped")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := st.Get("s1"); ok {
		t.Fatal("an expired session survived")
	}
	if st.Len() != 0 {
		t.Fatalf("Len = %d", st.Len())
	}
}

// TestPendingApprovalIsFindable: the resume path looks a session up by the
// approval it is waiting on, not by a session id the browser may have lost.
func TestPendingApprovalIsFindable(t *testing.T) {
	st := NewStore(time.Minute)
	s := st.Create("s1")
	s.Pending = &Pending{ApprovalID: "ap_1", Tool: "file.write"}
	st.Put(s)

	found, ok := st.FindByApproval("ap_1")
	if !ok || found.ID != "s1" {
		t.Fatalf("FindByApproval = %v, %v", found, ok)
	}
	if _, ok := st.FindByApproval("ap_2"); ok {
		t.Fatal("found a session for an unknown approval")
	}
	s.Pending = nil
	st.Put(s)
	if _, ok := st.FindByApproval("ap_1"); ok {
		t.Fatal("a decided approval still matches")
	}
}

// TestSweepDropsOnlyExpired.
func TestSweepDropsOnlyExpired(t *testing.T) {
	now := time.Unix(2000, 0)
	st := NewStore(time.Minute)
	st.now = func() time.Time { return now }
	st.Put(st.Create("old"))
	now = now.Add(30 * time.Second)
	st.Put(st.Create("new"))
	now = now.Add(45 * time.Second)

	if n := st.Sweep(); n != 1 {
		t.Fatalf("swept %d, want 1", n)
	}
	if st.Len() != 1 {
		t.Fatalf("Len = %d, want 1", st.Len())
	}
}

// TestCapEvictsOldest: a new turn never fails on bookkeeping. At the cap the
// store sweeps expired entries, then drops the least recently used session.
func TestCapEvictsOldest(t *testing.T) {
	now := time.Unix(3000, 0)
	st := NewStore(time.Hour)
	st.now = func() time.Time { return now }
	for i := 0; i < MaxSessions; i++ {
		st.Put(st.Create("s" + itoa(i)))
		now = now.Add(time.Second)
	}
	if st.Len() != MaxSessions {
		t.Fatalf("Len = %d, want %d", st.Len(), MaxSessions)
	}
	st.Create("newest")
	if st.Len() > MaxSessions {
		t.Fatalf("Len = %d after the cap, want <= %d", st.Len(), MaxSessions)
	}
	if _, ok := st.Get("s0"); ok {
		t.Fatal("the oldest session survived eviction")
	}
	if _, ok := st.Get("newest"); !ok {
		t.Fatal("the new session was evicted")
	}
}

var errStubNotFound = errors.New("approval not found")

// stubApprovals is the read side of the approval service. The loop only needs
// Get for PendingForSession; the other methods satisfy the interface.
type stubApprovals struct {
	rows map[string]approval.Approval
	err  error
}

func (s stubApprovals) Create(context.Context, approval.Request) (approval.Approval, error) {
	return approval.Approval{}, errors.New("not implemented")
}

func (s stubApprovals) Approve(context.Context, string, string) (approval.Approval, error) {
	return approval.Approval{}, errors.New("not implemented")
}

func (s stubApprovals) Reject(context.Context, string, string, string) (approval.Approval, error) {
	return approval.Approval{}, errors.New("not implemented")
}

func (s stubApprovals) Get(_ context.Context, id string) (approval.Approval, error) {
	if s.err != nil {
		return approval.Approval{}, s.err
	}
	a, ok := s.rows[id]
	if !ok {
		return approval.Approval{}, errStubNotFound
	}
	return a, nil
}

// TestPendingForSessionOnlyReportsLiveApprovals: the read-only view the
// conversation detail uses must disappear once the decision is made or the
// five-minute window closed, even though the in-memory session pointer is
// still there.
func TestPendingForSessionOnlyReportsLiveApprovals(t *testing.T) {
	now := time.Unix(4000, 0)
	live := approval.Approval{
		ID: "ap_live", Tool: "file.write", Status: approval.Pending,
		ExpiresAt: now.Add(time.Minute).UnixMilli(),
	}
	expired := approval.Approval{
		ID: "ap_live", Tool: "file.write", Status: approval.Pending,
		ExpiresAt: now.UnixMilli(),
	}
	decided := approval.Approval{
		ID: "ap_live", Tool: "file.write", Status: approval.Approved,
		ExpiresAt: now.Add(time.Minute).UnixMilli(),
	}
	cases := []struct {
		name string
		row  approval.Approval
		want bool
	}{
		{"live", live, true},
		{"expired window", expired, false},
		{"already decided", decided, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := NewStore(time.Hour)
			st.now = func() time.Time { return now }
			s := st.Create("s1")
			s.Pending = &Pending{ApprovalID: "ap_live", Tool: "file.write",
				Args: []byte(`{"path":"x"}`), CardID: "card_1", CallID: "call_1"}
			st.Put(s)
			r := &Runner{store: st, now: func() time.Time { return now },
				approvals: stubApprovals{rows: map[string]approval.Approval{"ap_live": tc.row}}}
			info, ok := r.PendingForSession(context.Background(), "s1")
			if ok != tc.want {
				t.Fatalf("PendingForSession = %v, want %v", ok, tc.want)
			}
			if !ok {
				return
			}
			if info.ApprovalID != "ap_live" || info.Tool != "file.write" ||
				info.CardID != "card_1" || info.CallID != "call_1" ||
				string(info.Args) != `{"path":"x"}` || info.ExpiresAt == 0 {
				t.Fatalf("info = %+v", info)
			}
		})
	}
	if _, ok := (&Runner{store: NewStore(time.Hour)}).PendingForSession(context.Background(), "missing"); ok {
		t.Fatal("an unknown session reported a pending approval")
	}
}

// TestCapNeverEvictsPendingSession pins the LRU rule: a conversation waiting
// for a human is not idle, and dropping it would lose the batch the human is
// about to approve. With every seat taken by a pending session the cap is
// exceeded on purpose.
func TestCapNeverEvictsPendingSession(t *testing.T) {
	now := time.Unix(5000, 0)
	st := NewStore(time.Hour)
	st.now = func() time.Time { return now }
	st.max = 2

	first := st.Create("a")
	first.Pending = &Pending{ApprovalID: "ap_a"}
	st.Put(first)
	now = now.Add(time.Second)
	second := st.Create("b")
	second.Pending = &Pending{ApprovalID: "ap_b"}
	st.Put(second)
	now = now.Add(time.Second)
	st.Create("c")

	for _, id := range []string{"a", "b", "c"} {
		if _, ok := st.Get(id); !ok {
			t.Fatalf("session %s was evicted; pending sessions must not be LRU material", id)
		}
	}
	if st.Len() != 3 {
		t.Fatalf("Len = %d, want 3 (over the cap rather than dropping approvals)", st.Len())
	}
}

// TestCapEvictsIdleSessionNotPending: the pending session survives while an
// idle one is the eviction candidate.
func TestCapEvictsIdleSessionNotPending(t *testing.T) {
	now := time.Unix(6000, 0)
	st := NewStore(time.Hour)
	st.now = func() time.Time { return now }
	st.max = 2

	idle := st.Create("idle")
	_ = idle
	now = now.Add(time.Second)
	waiting := st.Create("waiting")
	waiting.Pending = &Pending{ApprovalID: "ap_w"}
	st.Put(waiting)
	now = now.Add(time.Second)
	st.Create("new")

	if _, ok := st.Get("idle"); ok {
		t.Fatal("the idle session survived eviction")
	}
	if _, ok := st.Get("waiting"); !ok {
		t.Fatal("the pending session was evicted")
	}
	if _, ok := st.Get("new"); !ok {
		t.Fatal("the new session is missing")
	}
}
