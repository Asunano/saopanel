package audit

// SQLite audit sink: a hash-chained table with a single writer goroutine.
//
// Every event gets a hash over the previous hash and its own fixed fields. A
// later reader can therefore detect a deleted or edited row. Writes are
// buffered and flushed in batches: audit must never turn a normal request into
// a synchronous disk write, and a full queue must drop rather than block the
// operation being audited.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/rt"
)

// tsLayout is fixed-width on purpose: SQLite compares these strings for range
// queries, so a variable number of fractional digits would sort incorrectly at
// a second boundary.
const tsLayout = "2006-01-02T15:04:05.000000000Z07:00"

// SQLOptions wires the sink.
type SQLOptions struct {
	DB            *sql.DB
	Logger        *slog.Logger
	ArchiveDir    string
	RetentionDays int
}

type pending struct {
	ev     Event
	detail string
}

// SQLSink writes the hash chain. The zero value is not usable.
type SQLSink struct {
	db      *sql.DB
	log     *slog.Logger
	archive string
	retain  int
	ch      chan pending
	done    chan struct{}
	once    sync.Once
	sendMu  sync.RWMutex
	closed  atomic.Bool
	dropped atomic.Uint64
	failed  atomic.Uint64

	prev string
}

// NewSQLSink loads the last hash so a restart continues the same chain.
func NewSQLSink(o SQLOptions) (*SQLSink, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("audit: database handle is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.RetentionDays <= 0 {
		o.RetentionDays = 90
	}
	s := &SQLSink{
		db: o.DB, log: o.Logger, archive: o.ArchiveDir, retain: o.RetentionDays,
		ch: make(chan pending, 1024), done: make(chan struct{}),
	}
	if err := s.db.QueryRow(`SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&s.prev); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("audit: read last hash: %w", err)
	}
	return s, nil
}

// Start launches the writer and archive loops.
func (s *SQLSink) Start(ctx context.Context) {
	rt.Go("audit.sqlite", func(context.Context) { s.loop(ctx) })
	rt.Go("audit.archive", func(context.Context) { s.archiveLoop(ctx) })
}

// Emit never blocks the caller. A full queue is counted and logged by Close's
// final report; the operation itself proceeds.
func (s *SQLSink) Emit(ctx context.Context, ev Event) {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.closed.Load() {
		return
	}
	if ev.TS.IsZero() {
		ev.TS = time.Now().UTC()
	}
	ev.Extra = Redact(ev.Extra)
	detail, err := json.Marshal(ev.Extra)
	if err != nil || len(detail) == 0 || string(detail) == "null" {
		detail = []byte("{}")
	}
	select {
	case s.ch <- pending{ev: ev, detail: string(detail)}:
	default:
		s.dropped.Add(1)
	}
}

// Close drains the queue. It is safe to call more than once.
func (s *SQLSink) Close() {
	s.once.Do(func() {
		s.sendMu.Lock()
		s.closed.Store(true)
		close(s.ch)
		s.sendMu.Unlock()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			s.log.Warn("audit writer did not drain in time")
		}
		if n := s.dropped.Load(); n > 0 {
			s.log.Warn("audit events dropped", "count", n)
		}
		if n := s.failed.Load(); n > 0 {
			s.log.Warn("audit batches failed", "count", n)
		}
	})
}

func (s *SQLSink) loop(ctx context.Context) {
	defer close(s.done)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	batch := make([]pending, 0, 100)
	flush := func() {
		if len(batch) > 0 {
			s.flush(batch)
			batch = batch[:0]
		}
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case p, ok := <-s.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, p)
			if len(batch) >= 100 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (s *SQLSink) flush(batch []pending) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.failed.Add(1)
		s.log.Error("audit batch begin failed", "err", err)
		return
	}
	prev := s.prev
	for _, p := range batch {
		hash := chainHash(prev, p.ev, p.detail)
		target := p.ev.Path
		if target == "" {
			target = p.ev.Tool
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO audit_logs (ts, actor, event, target, detail_json, prev_hash, hash)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.ev.TS.UTC().Format(tsLayout), p.ev.Actor, p.ev.Event, target,
			p.detail, prev, hash)
		if err != nil {
			_ = tx.Rollback()
			s.failed.Add(1)
			s.log.Error("audit insert failed", "err", err)
			return
		}
		prev = hash
	}
	if err := tx.Commit(); err != nil {
		s.failed.Add(1)
		s.log.Error("audit batch commit failed", "err", err)
		return
	}
	s.prev = prev
}

func chainHash(prev string, ev Event, detail string) string {
	h := sha256.New()
	write := func(v string) {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	write(prev)
	write(ev.TS.UTC().Format(tsLayout))
	write(ev.Actor)
	write(ev.Event)
	write(ev.Module)
	write(ev.Tool)
	write(ev.Path)
	write(ev.SHA256)
	write(ev.ApprovalID)
	write(ev.SessionID)
	write(ev.Model)
	write(fmt.Sprintf("%d", ev.Tokens))
	write(detail)
	return hex.EncodeToString(h.Sum(nil))
}

// Query is the filter for GET /api/logs/audit.
type Query struct {
	From  time.Time
	To    time.Time
	Event string
	Actor string
	Page  int
	Size  int
}

// Row is one audit record as the API returns it.
type Row struct {
	ID       int64           `json:"id"`
	TS       string          `json:"ts"`
	Actor    string          `json:"actor,omitempty"`
	Event    string          `json:"event"`
	Target   string          `json:"target,omitempty"`
	Detail   json.RawMessage `json:"detail"`
	PrevHash string          `json:"prev_hash"`
	Hash     string          `json:"hash"`
}

// Page is one page of the trail.
type Page struct {
	Items []Row `json:"items"`
	Total int   `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

// QueryPage reads the newest rows first.
func (s *SQLSink) QueryPage(ctx context.Context, q Query) (Page, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Size <= 0 {
		q.Size = 50
	}
	if q.Size > 200 {
		q.Size = 200
	}
	where, args := auditWhere(q)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM audit_logs`+where, args...).Scan(&total); err != nil {
		return Page{}, err
	}
	args = append(args, q.Size, (q.Page-1)*q.Size)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ts, actor, event, target, detail_json, prev_hash, hash
		 FROM audit_logs`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	out := Page{Total: total, Page: q.Page, Size: q.Size, Items: []Row{}}
	for rows.Next() {
		var r Row
		var detail string
		if err := rows.Scan(&r.ID, &r.TS, &r.Actor, &r.Event, &r.Target, &detail, &r.PrevHash, &r.Hash); err != nil {
			return Page{}, err
		}
		if json.Valid([]byte(detail)) {
			r.Detail = json.RawMessage(detail)
		} else {
			r.Detail = json.RawMessage("{}")
		}
		out.Items = append(out.Items, r)
	}
	return out, rows.Err()
}

func auditWhere(q Query) (string, []any) {
	var clauses []string
	var args []any
	if !q.From.IsZero() {
		clauses = append(clauses, "ts >= ?")
		args = append(args, q.From.UTC().Format(tsLayout))
	}
	if !q.To.IsZero() {
		clauses = append(clauses, "ts <= ?")
		args = append(args, q.To.UTC().Format(tsLayout))
	}
	if v := strings.TrimSpace(q.Event); v != "" {
		clauses = append(clauses, "event = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(q.Actor); v != "" {
		clauses = append(clauses, "actor = ?")
		args = append(args, v)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}
