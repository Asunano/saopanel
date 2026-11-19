// Package sse is the bounded back-pressure layer for every server-sent stream
// (01 §1.7).
//
// A slow client must never turn into an unbounded slice of pending events. Each
// connection owns a fixed queue: metrics drop the oldest point, chat refuses to
// drop and is disconnected instead. Every write has a 5s deadline and every
// stream sends a comment frame every 15s so a reverse proxy keeps it open.
package sse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/rt"
)

// Policy is the per-stream queue rule.
type Policy struct {
	Name       string
	Queue      int
	DropOldest bool
}

// Metrics is the dashboard stream: 64 points, oldest dropped. A metric that is
// late is worthless; blocking the producer would slow the collector for every
// other client.
var Metrics = Policy{Name: "metrics", Queue: 64, DropOldest: true}

// Chat is the conversation stream: 256 events, nothing dropped. Losing a token
// corrupts the answer, so a client that cannot keep up is disconnected and told
// to reconnect.
var Chat = Policy{Name: "chat", Queue: 256, DropOldest: false}

// Errors returned before the first byte is written.
var (
	ErrTooMany    = errors.New("too many streams")
	ErrNoFlushing = errors.New("response writer cannot flush")
	// ErrOverflow is returned after headers when a non-dropping queue fills.
	ErrOverflow = errors.New("client is too slow")
)

const (
	defaultHeartbeat = 15 * time.Second
	writeTimeout     = 5 * time.Second
	defaultPerNode   = 20
	defaultTotal     = 500
)

// Event is one SSE frame.
type Event struct {
	Name string
	Data any
	ID   int64
}

// Hub caps concurrent connections per node and process-wide.
type Hub struct {
	mu         sync.Mutex
	perNode    map[string]int
	total      int
	maxPerNode int
	maxTotal   int
	heartbeat  time.Duration
}

// NewHub builds a hub with the 01 §1.7 limits.
func NewHub() *Hub {
	return &Hub{perNode: make(map[string]int), maxPerNode: defaultPerNode, maxTotal: defaultTotal, heartbeat: defaultHeartbeat}
}

// Acquire reserves a slot. The returned function releases it.
func (h *Hub) Acquire(node string) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.perNode[node] >= h.maxPerNode || h.total >= h.maxTotal {
		return nil, ErrTooMany
	}
	h.perNode[node]++
	h.total++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.perNode[node]--
		if h.perNode[node] <= 0 {
			delete(h.perNode, node)
		}
		h.total--
	}, nil
}

// Stats reports the current total and the per-node cap.
func (h *Hub) Stats() (total, cap int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.total, h.maxPerNode
}

type queue struct {
	ch     chan Event
	drop   bool
	full   chan struct{}
	closed bool
	mu     sync.Mutex
}

func newQueue(p Policy) *queue {
	n := p.Queue
	if n <= 0 {
		n = 64
	}
	return &queue{ch: make(chan Event, n), drop: p.DropOldest, full: make(chan struct{})}
}

// push never blocks. Metrics drop their oldest point; chat closes the full
// channel so the writer loop can end the connection.
func (q *queue) push(ev Event) bool {
	select {
	case q.ch <- ev:
		return true
	default:
	}
	if !q.drop {
		q.mu.Lock()
		if !q.closed {
			q.closed = true
			close(q.full)
		}
		q.mu.Unlock()
		return false
	}
	select {
	case <-q.ch:
	default:
	}
	select {
	case q.ch <- ev:
		return true
	default:
		return false
	}
}

// Serve streams until the client goes away, the producer stops or a write
// fails. Errors before the first byte are returned; after that they are logged
// and the connection is simply closed.
func Serve(w http.ResponseWriter, r *http.Request, hub *Hub, node string, p Policy, log *slog.Logger, produce func(context.Context, func(Event))) error {
	if log == nil {
		log = slog.Default()
	}
	release, err := hub.Acquire(node)
	if err != nil {
		return err
	}
	defer release()

	flusher, ok := w.(http.Flusher)
	if !ok {
		return ErrNoFlushing
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	q := newQueue(p)
	// done closes when the producer returns, which is how a finite stream (one
	// chat turn) ends: the queue is drained and the response is closed, so a
	// client reading to EOF sees the last frame instead of waiting for the
	// heartbeat forever.
	done := make(chan struct{})
	rt.Go("sse.produce."+p.Name, func(context.Context) {
		defer close(done)
		produce(ctx, func(ev Event) { q.push(ev) })
	})

	err = writeLoop(ctx, w, q, hub.heartbeat, done)
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Debug("sse stream ended", "stream", p.Name, "node", node, "err", err)
	}
	return err
}

func writeLoop(ctx context.Context, w http.ResponseWriter, q *queue, heartbeat time.Duration, done <-chan struct{}) error {
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	rc := http.NewResponseController(w)

	var id int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-q.full:
			return ErrOverflow
		case <-done:
			return drain(w, rc, q, &id)
		case <-ticker.C:
			if err := write(w, rc, []byte(": ping\n\n")); err != nil {
				return err
			}
		case ev := <-q.ch:
			id++
			if ev.ID == 0 {
				ev.ID = id
			}
			frame, err := encode(ev)
			if err != nil {
				return err
			}
			if err := write(w, rc, frame); err != nil {
				return err
			}
		}
	}
}

// drain writes whatever the producer queued before it returned, then stops.
// A chat turn that ends with done must actually reach the client.
func drain(w http.ResponseWriter, rc *http.ResponseController, q *queue, id *int64) error {
	for {
		select {
		case ev := <-q.ch:
			*id++
			if ev.ID == 0 {
				ev.ID = *id
			}
			frame, err := encode(ev)
			if err != nil {
				return err
			}
			if err := write(w, rc, frame); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// write applies the 5s deadline to every frame: a client that stops reading
// must not pin a goroutine and a socket forever.
func write(w http.ResponseWriter, rc *http.ResponseController, frame []byte) error {
	// Not every ResponseWriter supports deadlines (httptest does not). A
	// missing deadline is not a reason to refuse the stream.
	_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

func encode(ev Event) ([]byte, error) {
	var data []byte
	switch v := ev.Data.(type) {
	case nil:
		data = nil
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		var err error
		data, err = json.Marshal(v)
		if err != nil {
			return nil, err
		}
	}
	name := ev.Name
	if name == "" {
		name = "message"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "id: %d\nevent: %s\n", ev.ID, name)
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String()), nil
}
