package loop

// Regression tests for the conversation-scoped fixes (WS-B): card ids that stay
// unique across a rebuilt session, one executor per conversation, a context
// budget that counts what the request really carries, and the repeated-call
// breaker.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
)

// TestCardIDsAreUniqueAcrossSessions pins the TR-1 fix: a card id must not
// restart at card_1 when the in-memory session is rebuilt, because the saved
// transcript and the browser both key cards by that string.
func TestCardIDsAreUniqueAcrossSessions(t *testing.T) {
	st := NewStore(time.Minute)
	first, second := st.Create("sess_a"), st.Create("sess_b")
	for _, s := range []*Session{first, second} {
		if len(s.CardEpoch) != 8 {
			t.Fatalf("epoch = %q, want 4 random bytes as hex", s.CardEpoch)
		}
	}
	if first.CardEpoch == second.CardEpoch {
		t.Fatalf("two sessions share the epoch %q", first.CardEpoch)
	}
	if got, want := nextCardID(first), "card_"+first.CardEpoch+"_1"; got != want {
		t.Fatalf("first card = %q, want %q", got, want)
	}
	if got, want := nextCardID(first), "card_"+first.CardEpoch+"_2"; got != want {
		t.Fatalf("second card = %q, want %q", got, want)
	}
	// A session built by hand (tests, an older literal) must get an epoch on
	// first use instead of emitting a bare card_1 that collides with history.
	manual := &Session{}
	if got := nextCardID(manual); len(manual.CardEpoch) != 8 || !strings.HasPrefix(got, "card_"+manual.CardEpoch+"_") {
		t.Fatalf("manual session card = %q epoch = %q", got, manual.CardEpoch)
	}
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		for _, s := range []*Session{first, second} {
			id := nextCardID(s)
			if seen[id] {
				t.Fatalf("duplicate card id %q", id)
			}
			seen[id] = true
		}
	}
}

// TestTrimContextCountsToolArgumentsAndReasoning is L-1: the budget used to
// count only Content, so 100 bytes kept 200KB of request body.
func TestTrimContextCountsToolArgumentsAndReasoning(t *testing.T) {
	call := client.MessageToolCall{ID: "call_1", Type: "function"}
	call.Function.Name = "files.read"
	call.Function.Arguments = `{"path":"` + strings.Repeat("a", 100<<10) + `"}`
	assistant := client.Message{Role: "assistant",
		ReasoningContent: strings.Repeat("r", 100<<10),
		ToolCalls:        []client.MessageToolCall{call}}
	if got := groupSize([]client.Message{assistant}); got < 200<<10 {
		t.Fatalf("groupSize = %d, want it to count arguments and reasoning", got)
	}

	msgs := []client.Message{
		{Role: "user", Content: "old"},
		assistant,
		{Role: "tool", ToolCallID: "call_1", Content: "result"},
		{Role: "user", Content: "new"},
	}
	got := trimContext(msgs, 100)
	total := 0
	for _, m := range got {
		total += groupSize([]client.Message{m})
	}
	if total > 100 {
		t.Fatalf("trimmed context still carries %d characters of a 100-byte budget", total)
	}
	if len(got) != 1 || got[0].Content != "new" {
		t.Fatalf("trimmed = %+v, want only the newest question", got)
	}
}

// TestOversizedToolCallIsRefused pins the 64 KiB argument ceiling.
func TestOversizedToolCallIsRefused(t *testing.T) {
	big := client.ToolCall{ID: "call_1", Name: "files.read",
		Args: json.RawMessage(`{"path":"` + strings.Repeat("a", maxToolCallArgs) + `"}`)}
	if bad, ok := oversizedCall([]client.ToolCall{big}); !ok || bad.ID != "call_1" {
		t.Fatalf("oversized call not detected: %v %v", bad, ok)
	}
	if _, ok := oversizedCall([]client.ToolCall{{ID: "call_2", Name: "files.read",
		Args: json.RawMessage(`{"path":"/tmp/x"}`)}}); ok {
		t.Fatal("a normal call was refused")
	}
}

// TestLoopBreakerCountsRoundsNotRepeatsInOneBatch documents the breaker's unit:
// one assistant message may list the same call several times (each still gets a
// result), but choosing the same broken call again in a later round is the loop.
func TestLoopBreakerCountsRoundsNotRepeatsInOneBatch(t *testing.T) {
	r := &Runner{}
	call := client.ToolCall{Name: "site.create", Args: json.RawMessage(`{"domain":"e2e.example.com"}`)}
	s := &Session{}
	startBatch(s, []client.ToolCall{call, call, call})
	for i := 0; i < 3; i++ {
		r.noteOutcome(s, call, false, "precondition_required")
	}
	if s.loopDetected() {
		t.Fatal("three repeats inside one assistant message tripped the breaker")
	}
	startBatch(s, []client.ToolCall{call})
	r.noteOutcome(s, call, false, "precondition_required")
	if !s.loopDetected() {
		t.Fatal("the same failing call in a second round did not trip the breaker")
	}
	if s.FailTool != "site.create" || s.FailStreak != 2 {
		t.Fatalf("breaker state = %q/%d", s.FailTool, s.FailStreak)
	}

	r.noteOutcome(s, call, true, "")
	if s.loopDetected() {
		t.Fatal("a success did not clear the breaker")
	}
	// A different error code is a different failure, not a repeat.
	startBatch(s, []client.ToolCall{call})
	r.noteOutcome(s, call, false, "precondition_required")
	startBatch(s, []client.ToolCall{call})
	r.noteOutcome(s, call, false, "id_invalid")
	if s.loopDetected() {
		t.Fatal("two different errors tripped the breaker")
	}
	// Different arguments are a different attempt.
	other := client.ToolCall{Name: "site.create", Args: json.RawMessage(`{"domain":"other.example.com"}`)}
	startBatch(s, []client.ToolCall{call})
	r.noteOutcome(s, call, false, "id_invalid")
	startBatch(s, []client.ToolCall{other})
	r.noteOutcome(s, other, false, "id_invalid")
	if s.loopDetected() {
		t.Fatal("a different argument blob tripped the breaker")
	}
}

// TestTryLockSessionIsExclusive: many requests race for one conversation and
// exactly one wins; the map is cleaned up once nobody holds the lock.
func TestTryLockSessionIsExclusive(t *testing.T) {
	r := &Runner{}
	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	var releases []func()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			release, ok := r.TryLockSession("sess_race")
			if !ok {
				return
			}
			mu.Lock()
			winners++
			releases = append(releases, release)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()
	if winners != 1 {
		t.Fatalf("%d requests acquired the same session lock, want 1", winners)
	}
	for _, release := range releases {
		release()
	}
	if release, ok := r.TryLockSession("sess_race"); !ok {
		t.Fatal("the lock was not released")
	} else {
		release()
	}
	r.lockMu.Lock()
	left := len(r.locks)
	r.lockMu.Unlock()
	if left != 0 {
		t.Fatalf("%d lock entries leaked after every holder released", left)
	}
}

// blockingApprovals holds a Resume inside Approve, which is exactly the window
// in which a second /approve used to run the tool again and write a second tool
// result for one call id (C-1).
type blockingApprovals struct {
	approveErr error
	row        approval.Approval
	started    chan struct{}
	release    chan struct{}
	once       sync.Once
}

func (a *blockingApprovals) Create(context.Context, approval.Request) (approval.Approval, error) {
	return approval.Approval{ID: "ap_new", Nonce: "nonce"}, nil
}

func (a *blockingApprovals) Approve(context.Context, string, string) (approval.Approval, error) {
	a.once.Do(func() { close(a.started) })
	<-a.release
	return approval.Approval{}, a.approveErr
}

func (a *blockingApprovals) Reject(context.Context, string, string, string) (approval.Approval, error) {
	return approval.Approval{}, errors.New("not used")
}

func (a *blockingApprovals) Get(context.Context, string) (approval.Approval, error) {
	return a.row, nil
}

// countingInvoker counts executions without touching the network.
type countingInvoker struct {
	mu sync.Mutex
	n  int
}

func (i *countingInvoker) Invoke(context.Context, invoke.Request) (invoke.Envelope, int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	return invoke.Envelope{OK: true, Data: map[string]any{"ok": true}}, 0
}

func (i *countingInvoker) calls() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.n
}

// TestConcurrentResumeAnswersOneCallOnce is the C-1 regression: while one
// request is deciding, a second one is refused with turn_in_progress and the
// conversation ends with exactly one tool result per call.
func TestConcurrentResumeAnswersOneCallOnce(t *testing.T) {
	a := &blockingApprovals{
		approveErr: errors.New("approval was already approved"),
		row:        approval.Approval{ID: "ap_1", Status: approval.Used},
		started:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	inv := &countingInvoker{}
	r := newLoop(a, inv)
	s, _ := pendingSession(r)

	firstDone := make(chan error, 1)
	go func() {
		emit, _ := capture()
		_, err := r.Resume(context.Background(), "ap_1", "approve", "call", emit)
		firstDone <- err
	}()
	<-a.started

	emit2, evs2 := capture()
	_, err := r.Resume(context.Background(), "ap_1", "approve", "call", emit2)
	var codedErr *CodedError
	if !errors.As(err, &codedErr) || codedErr.Code != CodeTurnInProgress {
		t.Fatalf("second resume = %v, want %s", err, CodeTurnInProgress)
	}
	if len(*evs2) != 0 {
		t.Fatalf("the refused resume wrote frames: %+v", *evs2)
	}
	if got := inv.calls(); got != 0 {
		t.Fatalf("the refused resume executed the tool %d times", got)
	}

	close(a.release)
	if err := <-firstDone; err == nil {
		t.Fatal("the first resume returned no error")
	}

	var answered []string
	for _, m := range s.Messages {
		if m.Role == "tool" {
			answered = append(answered, m.ToolCallID)
		}
	}
	if strings.Join(answered, ",") != "call_1,call_2" {
		t.Fatalf("tool results = %v, want exactly one per call", answered)
	}
	if s.Pending != nil || s.Batch != nil {
		t.Fatalf("the decided session kept pending=%v batch=%d", s.Pending, len(s.Batch))
	}
}
