package ai

// The per-session execution lock at the HTTP boundary, and the loop's two
// budgets: the repeated-failure breaker and the per-call argument ceiling.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/sse"
)

// busyLoop is a stub orchestrator that parks inside Turn until the test lets it
// go, so a second request for the same conversation can be observed.
type busyLoop struct {
	mu      sync.Mutex
	held    map[string]bool
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBusyLoop() *busyLoop {
	return &busyLoop{held: map[string]bool{}, started: make(chan struct{}), release: make(chan struct{})}
}

func (l *busyLoop) TryLockSession(sessionID string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[sessionID] {
		return nil, false
	}
	l.held[sessionID] = true
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.held, sessionID)
	}, true
}

func (l *busyLoop) Turn(_ context.Context, sessionID string, _ ailp.TurnInput, emit ailp.Emitter) (ailp.TurnResult, error) {
	l.once.Do(func() { close(l.started) })
	<-l.release
	emit(ailp.EventDone, map[string]any{"finish_reason": "stop", "session_id": sessionID})
	return ailp.TurnResult{SessionID: sessionID}, nil
}

func (l *busyLoop) Resume(context.Context, string, string, string, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

// TestChatRejectsBusySessionWith409 is F-05 at the HTTP boundary: the second
// request is a JSON 409 before any SSE header is written.
func TestChatRejectsBusySessionWith409(t *testing.T) {
	loop := newBusyLoop()
	m := New(Deps{Loop: loop, Streams: sse.NewHub(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	srv := newServerFor(t, m)

	firstDone := make(chan string, 1)
	go func() {
		resp, err := http.Post(srv.URL+"/chat", "application/json",
			strings.NewReader(`{"message":"hi","session_id":"sess_busy"}`))
		if err != nil {
			firstDone <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		firstDone <- string(raw)
	}()
	<-loop.started

	status, body := postTo(t, srv, "/chat", `{"message":"hi","session_id":"sess_busy"}`)
	if status != http.StatusConflict {
		t.Fatalf("second chat status = %d body = %s", status, body)
	}
	if !strings.Contains(body, ailp.CodeTurnInProgress) {
		t.Fatalf("second chat body = %s", body)
	}
	close(loop.release)
	if raw := <-firstDone; !strings.Contains(raw, "event: done") {
		t.Fatalf("the first turn did not finish: %s", raw)
	}
	// The lock is released once the stream ends, so the conversation is usable.
	if status, body := postTo(t, srv, "/chat", `{"message":"again","session_id":"sess_busy"}`); status != 200 {
		t.Fatalf("after the turn: status = %d body = %s", status, body)
	}
}

// TestChatStopsRepeatedFailingCall is the A3/B5 breaker: the same tool with the
// same arguments failing again in the next model round ends the turn with
// tool_loop_detected instead of burning the budget.
func TestChatStopsRepeatedFailingCall(t *testing.T) {
	bad := toolCall("call_1", "drop_database", `{"name":"prod"}`)
	h := newHarness(t, newModel(t, bad, bad, text("never")), nil)
	evs, _ := chatEvents(t, h, "", "删库")

	e := find(t, evs, "error")
	if !strings.Contains(e.Data, ailp.CodeToolLoop) {
		t.Fatalf("error = %s", e.Data)
	}
	if n := eventCount(evs, "tool_call"); n != 2 {
		t.Fatalf("tool calls = %d, want the two identical attempts", n)
	}
	if n := eventCount(evs, "tool_result"); n != 2 {
		t.Fatalf("tool results = %d, want one per attempt", n)
	}
	if got := h.model.count(); got != 2 {
		t.Fatalf("model rounds = %d, want the turn to stop before a third", got)
	}
}

// TestChatRefusesOversizedToolArguments pins the 128 KiB per-call ceiling (L-1):
// the call is refused before it is announced or written into history.
func TestChatRefusesOversizedToolArguments(t *testing.T) {
	args := fmt.Sprintf(`{"path":%q}`, strings.Repeat("a", 130<<10))
	h := newHarness(t, newModel(t, toolCall("call_1", "file.read", args), text("never")), nil)
	evs, _ := chatEvents(t, h, "", "读一个巨大的路径")

	e := find(t, evs, "error")
	if !strings.Contains(e.Data, "args_too_large") {
		t.Fatalf("error = %s", e.Data)
	}
	if n := eventCount(evs, "tool_call"); n != 0 {
		t.Fatalf("an oversized call was announced %d times", n)
	}
	if got := h.model.count(); got != 1 {
		t.Fatalf("model rounds = %d", got)
	}
}
