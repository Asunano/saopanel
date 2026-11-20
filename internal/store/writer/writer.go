// Package writer is the panel's single SQLite write path.
//
// SQLite permits one write transaction at a time. Letting handlers issue their
// own INSERTs turns a busy database into a pile of SQLITE_BUSY errors, so every
// write is queued here and flushed in batches (100ms or 50 statements, 01 §1.6).
// A failed batch is retried by the caller; after five consecutive failures the
// writer flips to read-only and refuses new writes instead of hammering a
// broken disk.
package writer

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/rt"
)

// ErrReadOnly is returned once the writer has degraded. The UI is expected to
// show the degraded state; the API maps this error to a 503.
var ErrReadOnly = errors.New("store is read-only after repeated write failures")

// Options tunes the queue. Zero values use the defaults from 01 §1.6.
type Options struct {
	Logger *slog.Logger
	// Batch is the maximum statements per transaction (default 50).
	Batch int
	// FlushEvery bounds how long the first statement of a batch waits (100ms).
	FlushEvery time.Duration
	// MaxFailures is the number of consecutive failed batches before read-only
	// (default 5).
	MaxFailures int
	// Queue is the number of callers that may wait to enqueue (default 256).
	Queue int
}

// Stats is a cheap snapshot for tests and diagnostics.
type Stats struct {
	Queued   int    `json:"queued"`
	Writes   uint64 `json:"writes"`
	Batches  uint64 `json:"batches"`
	Failures uint64 `json:"failures"`
	ReadOnly bool   `json:"read_only"`
}

// Stmt is one statement in a group.
type Stmt struct {
	Query string
	Args  []any
}

type request struct {
	stmts []Stmt
	done  chan error
	// rows is a pointer because the request travels through a channel by
	// value: the batch must write the count where the caller can see it.
	rows *int64
}

// Writer serialises writes through one goroutine.
type Writer struct {
	db   *sql.DB
	log  *slog.Logger
	opts Options
	ch   chan request
	stop chan struct{}

	writes   atomic.Uint64
	batches  atomic.Uint64
	failures atomic.Uint64
	readOnly atomic.Bool
	failSeq  int
	started  atomic.Bool
	once     sync.Once
}

// Open prepares a writer over an existing *sql.DB. The DSN must already carry
// busy_timeout=5000; Open verifies it instead of trusting the caller.
func Open(db *sql.DB, o Options) (*Writer, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Batch <= 0 {
		o.Batch = 50
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 100 * time.Millisecond
	}
	if o.MaxFailures <= 0 {
		o.MaxFailures = 5
	}
	if o.Queue <= 0 {
		o.Queue = 256
	}
	var timeout int
	if err := db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
		return nil, err
	}
	if timeout < 5000 {
		return nil, errors.New("writer: busy_timeout must be at least 5000ms")
	}
	return &Writer{
		db:   db,
		log:  o.Logger,
		opts: o,
		ch:   make(chan request, o.Queue),
		stop: make(chan struct{}),
	}, nil
}

// Start launches the flush loop. It is safe to call once; later calls are
// no-ops. The loop drains queued statements before returning on ctx.Done.
func (w *Writer) Start(ctx context.Context) {
	if !w.started.CompareAndSwap(false, true) {
		return
	}
	rt.Go("writer.flush", func(context.Context) { w.loop(ctx) })
}

// Exec queues one statement and waits for the batch that contains it to
// commit. The database has committed by the time Exec returns nil.
func (w *Writer) Exec(ctx context.Context, query string, args ...any) error {
	_, err := w.exec(ctx, query, args)
	return err
}

// ExecResult is Exec plus the number of rows the statement affected, for
// guarded updates such as `... WHERE status='queued'`.
func (w *Writer) ExecResult(ctx context.Context, query string, args ...any) (int64, error) {
	return w.exec(ctx, query, args)
}

// ExecGroup queues several statements as one transaction: either every one of
// them commits or none does. The job log needs this — the insert, the ring trim
// and the jobs metadata must never be visible apart.
func (w *Writer) ExecGroup(ctx context.Context, stmts []Stmt) error {
	if len(stmts) == 0 {
		return nil
	}
	if w.readOnly.Load() {
		return ErrReadOnly
	}
	req := request{stmts: stmts, done: make(chan error, 1)}
	select {
	case w.ch <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-w.stop:
		return errors.New("writer is closed")
	}
	select {
	case err := <-req.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *Writer) exec(ctx context.Context, query string, args []any) (int64, error) {
	if w.readOnly.Load() {
		return 0, ErrReadOnly
	}
	var affected int64
	req := request{stmts: []Stmt{{Query: query, Args: args}}, done: make(chan error, 1), rows: &affected}
	select {
	case w.ch <- req:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-w.stop:
		return 0, errors.New("writer is closed")
	}
	select {
	case err := <-req.done:
		return affected, err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// Close stops accepting writes and waits for the loop to drain. Calling it
// twice is safe.
func (w *Writer) Close() {
	w.once.Do(func() { close(w.stop) })
}

// ReadOnly reports the degraded state.
func (w *Writer) ReadOnly() bool { return w.readOnly.Load() }

// Stats returns counters without touching the queue.
func (w *Writer) Stats() Stats {
	return Stats{
		Queued:   len(w.ch),
		Writes:   w.writes.Load(),
		Batches:  w.batches.Load(),
		Failures: w.failures.Load(),
		ReadOnly: w.readOnly.Load(),
	}
}

// loop is the only goroutine that writes. It waits for one statement, then
// gives the queue up to FlushEvery to fill, then commits one transaction.
func (w *Writer) loop(ctx context.Context) {
	for {
		select {
		case <-w.stop:
			w.drain()
			return
		case <-ctx.Done():
			w.drain()
			return
		case first := <-w.ch:
			w.flush(ctx, first)
		}
	}
}

// flush commits first plus everything else that arrives inside the window.
func (w *Writer) flush(ctx context.Context, first request) {
	batch := []request{first}
	timer := time.NewTimer(w.opts.FlushEvery)
	defer timer.Stop()

collect:
	for len(batch) < w.opts.Batch {
		select {
		case req := <-w.ch:
			batch = append(batch, req)
		case <-timer.C:
			break collect
		case <-w.stop:
			break collect
		case <-ctx.Done():
			break collect
		}
	}
	w.commit(ctx, batch)
}

func (w *Writer) commit(ctx context.Context, batch []request) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		w.fail(batch, err)
		return
	}
	statements := 0
	for i := range batch {
		for _, stmt := range batch[i].stmts {
			res, err := tx.ExecContext(ctx, stmt.Query, stmt.Args...)
			if err != nil {
				tx.Rollback()
				w.fail(batch, err)
				return
			}
			statements++
			n, _ := res.RowsAffected()
			if batch[i].rows != nil {
				*batch[i].rows = n
			}
		}
	}
	if err := tx.Commit(); err != nil {
		w.fail(batch, err)
		return
	}
	w.writes.Add(uint64(statements))
	w.batches.Add(1)
	w.failSeq = 0
	for _, req := range batch {
		req.done <- nil
	}
}

// fail reports one error to every caller in the batch and opens the breaker
// after MaxFailures consecutive failed batches.
func (w *Writer) fail(batch []request, err error) {
	w.failures.Add(1)
	w.failSeq++
	w.log.Error("write batch failed", "statements", len(batch), "consecutive", w.failSeq, "err", err)
	for _, req := range batch {
		req.done <- err
	}
	if w.failSeq >= w.opts.MaxFailures && w.readOnly.CompareAndSwap(false, true) {
		audit.Emit(context.Background(), audit.Event{
			Event: "store.read_only",
			Extra: map[string]any{"failed_batches": w.failSeq, "err": err.Error()},
		})
	}
}

// drain flushes whatever is already queued on shutdown, without waiting for
// new work.
func (w *Writer) drain() {
	for {
		batch := make([]request, 0, w.opts.Batch)
	fill:
		for len(batch) < w.opts.Batch {
			select {
			case req := <-w.ch:
				batch = append(batch, req)
			default:
				break fill
			}
		}
		if len(batch) == 0 {
			return
		}
		w.commit(context.Background(), batch)
	}
}
