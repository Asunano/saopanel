package loop

import (
	"testing"
	"time"

	"saopanel/internal/ai/client"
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
