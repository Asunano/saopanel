package ai

// Reading the transcript: every test in this module asserts on the SSE frames
// the chat endpoint wrote, so decoding them once here keeps the assertions in
// the test files about behaviour rather than about JSON.

import (
	"encoding/json"
	"testing"
)

func eventData(t *testing.T, e event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Data), &m); err != nil {
		t.Fatalf("decode %s: %v (%s)", e.Name, err, e.Data)
	}
	return m
}

func chatEvents(t *testing.T, h *harness, session, message string) ([]event, string) {
	t.Helper()
	body := `{"message":` + quote(message) + ``
	if session != "" {
		body += `,"session_id":` + quote(session)
	}
	body += `}`
	status, raw := postTo(t, h.srv, "/chat", body)
	if status != 200 {
		t.Fatalf("chat status = %d body = %s", status, raw)
	}
	return events(t, raw), session
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func eventCount(evs []event, name string) int {
	n := 0
	for _, e := range evs {
		if e.Name == name {
			n++
		}
	}
	return n
}

func doneSession(t *testing.T, evs []event) string {
	t.Helper()
	d := find(t, evs, "done")
	var m map[string]any
	_ = json.Unmarshal([]byte(d.Data), &m)
	sid, _ := m["session_id"].(string)
	return sid
}

func approvalID(t *testing.T, evs []event) string {
	t.Helper()
	a := find(t, evs, "approval_required")
	var m map[string]any
	_ = json.Unmarshal([]byte(a.Data), &m)
	id, _ := m["approval_id"].(string)
	if id == "" {
		t.Fatalf("no approval id: %s", a.Data)
	}
	return id
}

func terminal(t *testing.T, raw string) (event, event) {
	t.Helper()
	evs := events(t, raw)
	counts := map[string]int{}
	for _, e := range evs {
		counts[e.Name]++
	}
	if counts["error"] != 1 || counts["done"] != 1 {
		t.Fatalf("terminal frames = %+v body=%s", counts, raw)
	}
	return find(t, evs, "error"), find(t, evs, "done")
}
