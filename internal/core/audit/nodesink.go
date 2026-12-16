package audit

// NodeSink is the agent's own audit trail (state/node.db). It is the node-side
// twin of SQLSink: same hash-chain idea, different table.
//
// The node schema carries node_id and client_id because an agent can be moved
// between panels during its life (migrations/node/0001_init.sql), and the chain
// covers both so a row cannot be re-attributed to another panel. 0003 adds
// approval_jti and request_id: the spent token and the request the row belongs
// to, both written as columns rather than left in detail_json. The writer is
// still a single goroutine: SQLite has one write transaction, and a chain only
// means something if every row is appended in order.
//
// Emit never blocks the operation being audited. A full queue drops events and
// counts them: an agent that stalls its file write because the audit disk is
// slow is worse than an audit gap reported at shutdown.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/rt"
)

// nodeQueueDefault is the burst an agent absorbs before dropping. The agent
// emits far fewer events than the panel (a handful per tool call), so a small
// queue is enough and makes a stuck writer visible instead of hiding it behind
// megabytes of backlog.
const nodeQueueDefault = 256

// nodeDrainTimeout bounds how long Close waits for the writer. An agent that
// cannot drain in five seconds has a broken database; blocking shutdown longer
// only delays the operator seeing the error.
const nodeDrainTimeout = 5 * time.Second

// nodeWriteTimeout bounds one INSERT so a locked database cannot park the
// writer forever (the panel's own sink uses the same budget).
const nodeWriteTimeout = 10 * time.Second

// NodeOptions wires the agent sink. DB must already have the node schema
// applied (store.OpenNode does that); NodeID and ClientID are stamped on every
// row and are part of the hash.
type NodeOptions struct {
	DB       *sql.DB
	NodeID   string
	ClientID string
	Logger   *slog.Logger
	Now      func() time.Time
	Queue    int
}

// nodePending is one buffered event with its serialised detail. Serialising in
// Emit keeps JSON work off the writer goroutine, which only does SQLite I/O.
type nodePending struct {
	ev     Event
	detail string
}

// NodeSink writes the agent's hash chain. The zero value is not usable; use
// NewNodeSink.
type NodeSink struct {
	db       *sql.DB
	nodeID   string
	clientID string
	log      *slog.Logger
	now      func() time.Time
	ch       chan nodePending

	done    chan struct{}
	once    sync.Once
	sendMu  sync.RWMutex
	started bool
	closed  atomic.Bool
	dropped atomic.Uint64
	failed  atomic.Uint64
	written atomic.Uint64

	// prev is touched only by the writer (or by Close when Start was never
	// called), never by Emit.
	prev string
}

// NodeSink is a Sink: the agent installs it through SetSink like the panel's
// SQLSink, and call sites never know which one they are talking to.
var _ Sink = (*NodeSink)(nil)

// NewNodeSink loads the last hash so a restart continues the same chain instead
// of starting a second one. An existing table with no rows is a fresh chain;
// any other query error is fatal, because writing a new chain over an unreadable
// old one would hide rows rather than add to them.
func NewNodeSink(o NodeOptions) (*NodeSink, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("audit: node database handle is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Queue <= 0 {
		o.Queue = nodeQueueDefault
	}
	s := &NodeSink{
		db: o.DB, nodeID: o.NodeID, clientID: o.ClientID,
		log: o.Logger, now: o.Now,
		ch:   make(chan nodePending, o.Queue),
		done: make(chan struct{}),
	}
	if err := s.db.QueryRow(`SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&s.prev); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("audit: read last node hash: %w", err)
	}
	return s, nil
}

// Start launches the single writer. Calling it twice, or after Close, is a
// no-op: a sink has exactly one writer.
func (s *NodeSink) Start(ctx context.Context) {
	s.sendMu.Lock()
	if s.started || s.closed.Load() {
		s.sendMu.Unlock()
		return
	}
	s.started = true
	s.sendMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	rt.Go("audit.node", func(context.Context) { s.loop(ctx) })
}

// Emit buffers the event. TS is filled in when the producer left it zero, the
// Extra map is redacted again (the global Emit already does, but a sink must
// not depend on its caller) and serialised now. A full queue increments
// Dropped and logs a warning; the audited operation proceeds.
func (s *NodeSink) Emit(ctx context.Context, ev Event) {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.closed.Load() {
		return
	}
	if ev.TS.IsZero() {
		ev.TS = s.now().UTC()
	}
	ev.Extra = Redact(ev.Extra)
	detail, err := json.Marshal(ev.Extra)
	if err != nil || len(detail) == 0 || string(detail) == "null" {
		detail = []byte("{}")
	}
	select {
	case s.ch <- nodePending{ev: ev, detail: string(detail)}:
	default:
		s.dropped.Add(1)
		s.log.Warn("node audit queue full, event dropped",
			"event", ev.Event, "queue", cap(s.ch))
	}
}

// Close stops the queue, drains it and reports drops/failures. It is safe to
// call more than once. When Start was never called the queue is drained inline,
// so Emit+Close still writes every event.
func (s *NodeSink) Close() {
	s.once.Do(func() {
		s.sendMu.Lock()
		s.closed.Store(true)
		started := s.started
		close(s.ch)
		s.sendMu.Unlock()
		if !started {
			for p := range s.ch {
				s.write(p)
			}
			s.report()
			return
		}
		select {
		case <-s.done:
		case <-time.After(nodeDrainTimeout):
			s.log.Warn("node audit writer did not drain in time")
		}
	})
}

// Dropped is the number of events shed because the queue was full.
func (s *NodeSink) Dropped() uint64 { return s.dropped.Load() }

// Failed is the number of rows the writer could not insert.
func (s *NodeSink) Failed() uint64 { return s.failed.Load() }

// Written is the number of rows committed to the chain.
func (s *NodeSink) Written() uint64 { return s.written.Load() }

// loop is the single writer. A cancelled context stops the select loop but
// still drains: Close is what ends the queue, and a signal must not discard
// events that were already accepted.
func (s *NodeSink) loop(ctx context.Context) {
	defer close(s.done)
	defer s.report()
	for {
		select {
		case p, ok := <-s.ch:
			if !ok {
				return
			}
			s.write(p)
		case <-ctx.Done():
			for p := range s.ch {
				s.write(p)
			}
			return
		}
	}
}

func (s *NodeSink) write(p nodePending) {
	if err := s.insert(p); err != nil {
		s.failed.Add(1)
		s.log.Error("node audit insert failed", "event", p.ev.Event, "err", err)
		// The chain's source of truth is the table, not this goroutine: after a
		// failed append, re-read the last committed hash so the next row links
		// to what is actually on disk instead of to the row that never landed.
		s.rereadPrev()
		return
	}
	s.written.Add(1)
}

func (s *NodeSink) insert(p nodePending) error {
	ctx, cancel := context.WithTimeout(context.Background(), nodeWriteTimeout)
	defer cancel()
	prev := s.prev
	hash := nodeChainHash(prev, p.ev, s.clientID, s.nodeID, p.detail)
	target := p.ev.Path
	if target == "" {
		target = p.ev.Tool
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_logs
		   (ts, actor, client_id, node_id, event, target, approval_jti, request_id,
		    detail_json, prev_hash, hash)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ev.TS.UTC().Format(tsLayout), p.ev.Actor, s.clientID, s.nodeID,
		p.ev.Event, target, p.ev.ApprovalJTI, p.ev.RequestID, p.detail, prev, hash)
	if err != nil {
		return err
	}
	s.prev = hash
	return nil
}

// rereadPrev recovers the chain tail after a failed insert. A failed re-read
// keeps the current prev: further inserts will fail against the same broken
// database and are counted, which is more honest than resetting the chain.
func (s *NodeSink) rereadPrev() {
	ctx, cancel := context.WithTimeout(context.Background(), nodeWriteTimeout)
	defer cancel()
	var last string
	err := s.db.QueryRowContext(ctx,
		`SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&last)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.prev = ""
	case err != nil:
		s.log.Error("node audit re-read last hash failed", "err", err)
	default:
		s.prev = last
	}
}

func (s *NodeSink) report() {
	if n := s.dropped.Load(); n > 0 {
		s.log.Warn("node audit events dropped", "count", n)
	}
	if n := s.failed.Load(); n > 0 {
		s.log.Warn("node audit events failed", "count", n)
	}
}

// nodeChainHash covers every fixed field plus the identity the row was written
// with, NUL-separated so "a"+"bc" and "ab"+"c" cannot collide. approval_jti and
// request_id are covered too: they are the row's link to the approval and to the
// request, and a column the hash ignores could be rewritten without breaking the
// chain. The panel's chainHash is deliberately not reused: it is unexported, it
// lacks node/client ids and its column order differs.
func nodeChainHash(prev string, ev Event, clientID, nodeID, detail string) string {
	h := sha256.New()
	write := func(v string) {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	write(prev)
	write(ev.TS.UTC().Format(tsLayout))
	write(ev.Actor)
	write(clientID)
	write(nodeID)
	write(ev.Event)
	write(ev.Module)
	write(ev.Tool)
	write(ev.Path)
	write(ev.SHA256)
	write(ev.ApprovalID)
	write(ev.ApprovalJTI)
	write(ev.RequestID)
	write(ev.SessionID)
	write(ev.Model)
	write(strconv.Itoa(ev.Tokens))
	write(detail)
	return hex.EncodeToString(h.Sum(nil))
}
