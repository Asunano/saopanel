package sse

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsQueueDropsOldest(t *testing.T) {
	q := newQueue(Metrics)
	for i := 0; i < 100; i++ {
		if !q.push(Event{ID: int64(i), Data: i}) {
			t.Fatalf("push %d failed", i)
		}
	}
	if len(q.ch) != Metrics.Queue {
		t.Fatalf("queue length = %d, want %d", len(q.ch), Metrics.Queue)
	}
	first := <-q.ch
	if first.ID != int64(100-Metrics.Queue) {
		t.Fatalf("oldest kept id = %d, want %d", first.ID, 100-Metrics.Queue)
	}
}

func TestChatQueueRefusesAndSignals(t *testing.T) {
	q := newQueue(Chat)
	for i := 0; i < Chat.Queue; i++ {
		if !q.push(Event{Data: i}) {
			t.Fatalf("push %d failed", i)
		}
	}
	if q.push(Event{Data: "overflow"}) {
		t.Fatal("chat queue accepted event 257")
	}
	select {
	case <-q.full:
	default:
		t.Fatal("overflow channel was not closed")
	}
}

func TestHubCapsPerNode(t *testing.T) {
	h := NewHub()
	for i := 0; i < 20; i++ {
		if _, err := h.Acquire("node-a"); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
	}
	if _, err := h.Acquire("node-a"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("21st acquire = %v, want ErrTooMany", err)
	}
	if _, err := h.Acquire("node-b"); err != nil {
		t.Fatalf("node-b should still connect: %v", err)
	}
}

func TestServeStreamsEvents(t *testing.T) {
	hub := NewHub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = Serve(w, r, hub, "n1", Metrics, nil, func(ctx context.Context, send func(Event)) {
			send(Event{Name: "metrics", Data: map[string]int{"cpu": 7}})
			<-ctx.Done()
		})
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	var got []string
	for sc.Scan() {
		line := sc.Text()
		if line == "" && len(got) > 0 {
			break
		}
		if strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "data:") {
			got = append(got, line)
		}
	}
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "event: metrics") || !strings.Contains(joined, `"cpu":7`) {
		t.Fatalf("stream body = %q", joined)
	}
}

func TestServeRejectsWhenFull(t *testing.T) {
	hub := NewHub()
	for i := 0; i < 20; i++ {
		if _, err := hub.Acquire("n1"); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	err := Serve(rec, httptest.NewRequest(http.MethodGet, "/", nil), hub, "n1", Metrics, nil,
		func(context.Context, func(Event)) {})
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("err = %v, want ErrTooMany", err)
	}
}

func TestEncodeSplitsLines(t *testing.T) {
	frame, err := encode(Event{ID: 3, Name: "log", Data: "a\nb"})
	if err != nil {
		t.Fatal(err)
	}
	body := string(frame)
	if strings.Count(body, "data: ") != 2 {
		t.Fatalf("frame = %q", body)
	}
	if !strings.Contains(body, "id: 3") || !strings.HasSuffix(body, "\n\n") {
		t.Fatalf("frame = %q", body)
	}
}
