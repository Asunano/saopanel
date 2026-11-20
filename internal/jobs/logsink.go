package jobs

// Batching for the job log.
//
// A job log is chatty: an install writes a line per step, a cron task writes
// whatever its command prints. One INSERT per line would cost more than the work
// being logged, so lines are collected and written 50 at a time or every 100ms,
// whichever comes first, and flushed when the job reaches a terminal state.
//
// Sequence numbers are assigned here, never by the caller. Two writers that each
// think they know the next number is how a log gets gaps and duplicate primary
// keys; one sequencer per job makes both impossible.

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LogFlushEvery is the batch window, and MaxLogBatch the batch size.
const LogFlushEvery = 100 * time.Millisecond

// LogSink is the storage side.
type LogSink interface {
	AppendLogs(ctx context.Context, jobID string, lines []LogLine) error
	LastLogSeq(ctx context.Context, jobID string) (int64, error)
}

// LogBatcher collects lines and writes them in batches. It is safe for
// concurrent use: several jobs can be logging at once.
type LogBatcher struct {
	sink LogSink
	log  *slog.Logger

	mu    sync.Mutex
	buf   map[string][]LogLine
	last  map[string]int64
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
	dirty bool
}

// NewLogBatcher builds a batcher over a sink.
func NewLogBatcher(sink LogSink, lg *slog.Logger) *LogBatcher {
	if lg == nil {
		lg = slog.Default()
	}
	return &LogBatcher{
		sink: sink, log: lg,
		buf: map[string][]LogLine{}, last: map[string]int64{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

// Start runs the flush loop until ctx is cancelled or Close is called.
func (b *LogBatcher) Start(ctx context.Context) {
	ticker := time.NewTicker(LogFlushEvery)
	defer ticker.Stop()
	defer close(b.done)
	for {
		select {
		case <-ctx.Done():
			b.flushAll()
			return
		case <-b.stop:
			b.flushAll()
			return
		case <-ticker.C:
			b.flushAll()
		}
	}
}

// Close stops the loop and writes what is left.
func (b *LogBatcher) Close() {
	b.once.Do(func() { close(b.stop) })
	<-b.done
}

// Append adds one line, truncating it to the per-line budget.
func (b *LogBatcher) Append(jobID, level, stream, line string) {
	if jobID == "" {
		return
	}
	if level == "" {
		level = "info"
	}
	if stream == "" {
		stream = "stdout"
	}
	line = TruncateLine(strings.TrimRight(line, "\r\n"))

	b.mu.Lock()
	if _, ok := b.last[jobID]; !ok {
		// A restart picks up where the old process stopped instead of starting at
		// one and colliding with rows that are already there.
		seq, err := b.sink.LastLogSeq(context.Background(), jobID)
		if err != nil {
			b.mu.Unlock()
			b.log.Warn("seed the log sequence", "job", jobID, "err", err)
			return
		}
		b.last[jobID] = seq
	}
	next := b.last[jobID] + 1
	b.last[jobID] = next
	b.buf[jobID] = append(b.buf[jobID], LogLine{Seq: next, TS: nowMS(), Level: level, Stream: stream, Line: line})
	full := len(b.buf[jobID]) >= MaxLogBatch
	b.mu.Unlock()

	if full {
		b.Flush(jobID)
	}
}

// Flush writes whatever is buffered for one job.
func (b *LogBatcher) Flush(jobID string) {
	b.mu.Lock()
	lines := b.buf[jobID]
	delete(b.buf, jobID)
	b.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.sink.AppendLogs(ctx, jobID, lines); err != nil {
		b.log.Warn("write the job log", "job", jobID, "lines", len(lines), "err", err)
	}
}

func (b *LogBatcher) flushAll() {
	b.mu.Lock()
	ids := make([]string, 0, len(b.buf))
	for id := range b.buf {
		ids = append(ids, id)
	}
	b.mu.Unlock()
	for _, id := range ids {
		b.Flush(id)
	}
}

// Forget drops the sequence bookkeeping for a finished job. The rows stay; only
// the in-memory position goes, so a long-lived panel does not grow a map entry
// per job it has ever run.
func (b *LogBatcher) Forget(jobID string) {
	b.Flush(jobID)
	b.mu.Lock()
	delete(b.last, jobID)
	b.mu.Unlock()
}
