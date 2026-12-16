package ai

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/sse"
)

func chatServer(t *testing.T, loop Loop) *httptest.Server {
	t.Helper()
	return newServerFor(t, New(Deps{Loop: loop, Streams: sse.NewHub()}))
}

type terminalLoop struct {
	err    error
	frames []string
}

func (l *terminalLoop) Turn(_ context.Context, _ string, _ ailp.TurnInput,
	emit ailp.Emitter) (ailp.TurnResult, error) {
	for _, name := range l.frames {
		emit(name, map[string]any{"session_id": "sess_test"})
	}
	return ailp.TurnResult{SessionID: "sess_test", Model: "m"}, l.err
}

func (l *terminalLoop) Resume(context.Context, string, string, string, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

func TestChatHandlerSynthesizesMissingTerminalFrames(t *testing.T) {
	loop := &terminalLoop{err: errors.New("boom")}
	status, body := postTo(t, chatServer(t, loop), "/chat", `{"message":"hi"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, body)
	}
	counts := map[string]int{}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "event: ") {
			counts[strings.TrimPrefix(line, "event: ")]++
		}
	}
	if counts["error"] != 1 || counts["done"] != 1 {
		t.Fatalf("terminal frames = %+v body=%s", counts, body)
	}
	if !strings.Contains(body, "turn_failed") {
		t.Fatalf("error code missing: %s", body)
	}
}

func TestChatHandlerDoesNotDuplicateExistingTerminalFrames(t *testing.T) {
	loop := &terminalLoop{err: errors.New("boom"), frames: []string{"error", "done"}}
	status, body := postTo(t, chatServer(t, loop), "/chat", `{"message":"hi"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, body)
	}
	if c := strings.Count(body, "event: error\n"); c != 1 {
		t.Fatalf("error frames = %d body=%s", c, body)
	}
	if c := strings.Count(body, "event: done\n"); c != 1 {
		t.Fatalf("done frames = %d body=%s", c, body)
	}
}

func TestChatHandlerAddsDoneAfterErrorOnly(t *testing.T) {
	loop := &terminalLoop{err: errors.New("boom"), frames: []string{"error"}}
	status, body := postTo(t, chatServer(t, loop), "/chat", `{"message":"hi"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, body)
	}
	if c := strings.Count(body, "event: error\n"); c != 1 {
		t.Fatalf("error frames = %d body=%s", c, body)
	}
	if c := strings.Count(body, "event: done\n"); c != 1 {
		t.Fatalf("done frames = %d body=%s", c, body)
	}
}
