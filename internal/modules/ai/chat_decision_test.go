package ai

import (
	"context"
	"net/http"
	"strings"
	"testing"

	ailp "saopanel/internal/ai/loop"
)

type decisionLoop struct {
	decisions []string
}

func (l *decisionLoop) Turn(context.Context, string, ailp.TurnInput, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

func (l *decisionLoop) Resume(_ context.Context, _ string, decision string, _ string, emit ailp.Emitter) (ailp.TurnResult, error) {
	l.decisions = append(l.decisions, decision)
	emit("done", map[string]any{"session_id": "sess_test", "finish_reason": "stop"})
	return ailp.TurnResult{SessionID: "sess_test"}, nil
}

// The decision is part of the API: empty, unknown and the removed "reject"
// alias are 422, never a silent approve.
func TestApproveDecisionIsStrict(t *testing.T) {
	bad := []struct{ name, body string }{
		{"empty", `{"approval_id":"ap_1","decision":""}`},
		{"missing", `{"approval_id":"ap_1"}`},
		{"unknown", `{"approval_id":"ap_1","decision":"foo"}`},
		{"reject alias", `{"approval_id":"ap_1","decision":"reject"}`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			r := &decisionLoop{}
			status, body := postTo(t, newServerFor(t, New(Deps{Loop: r})), "/approve", tc.body)
			if status != http.StatusUnprocessableEntity || !strings.Contains(body, "invalid_decision") {
				t.Fatalf("status = %d, body = %s", status, body)
			}
			if len(r.decisions) != 0 {
				t.Fatalf("a rejected decision reached the loop: %+v", r.decisions)
			}
		})
	}
}

func TestApproveDecisionPassesThrough(t *testing.T) {
	for _, decision := range []string{"approve", "deny", " APPROVE "} {
		r := &decisionLoop{}
		status, body := postTo(t, newServerFor(t, New(Deps{Loop: r})), "/approve",
			`{"approval_id":"ap_1","decision":"`+decision+`"}`)
		if status != http.StatusOK {
			t.Fatalf("%q: status = %d, body = %s", decision, status, body)
		}
		if len(r.decisions) != 1 {
			t.Fatalf("%q: decisions = %+v", decision, r.decisions)
		}
	}
}
