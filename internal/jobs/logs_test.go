package jobs

// The job log: batching, the per-line cut, the ring, and paging by sequence.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

// newLogStore gives a real SQLite database with the migrations applied, because
// the ring is SQL and a fake would test the fake.
func newLogStore(t *testing.T) (*Store, *writer.Writer) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "saopanel.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 10 * time.Millisecond})
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	w.Start(context.Background())
	t.Cleanup(func() { w.Close(); _ = db.Close() })
	return NewStore(db.SQL(), w), w
}

func seedJob(t *testing.T, st *Store, id string) {
	t.Helper()
	j := Job{ID: id, Kind: KindProbe, Target: "t", Status: StatusRunning,
		Priority: PriorityManual, IdempotencyKey: id, Attempt: 1, CreatedAt: time.Now().UTC()}
	if err := st.Insert(context.Background(), j); err != nil {
		t.Fatalf("insert job: %v", err)
	}
}

// TestLogBatchIsWrittenInOneGo: 50 lines arrive between ticks, they go out
// together rather than as 50 statements.
func TestLogBatchIsWrittenInOneGo(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	lines := make([]LogLine, 0, 50)
	for i := 1; i <= 50; i++ {
		lines = append(lines, LogLine{Seq: int64(i), TS: nowMS(), Level: "info", Stream: "stdout", Line: "line"})
	}
	if err := st.AppendLogs(context.Background(), "j1", lines); err != nil {
		t.Fatalf("append: %v", err)
	}
	got, more, err := st.LogRange(context.Background(), "j1", 0, 100)
	if err != nil {
		t.Fatalf("range: %v", err)
	}
	if len(got) != 50 || more {
		t.Fatalf("got %d lines, more=%v", len(got), more)
	}
	meta, err := st.LogMeta(context.Background(), "j1")
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	if meta.FirstSeq != 1 || meta.Truncated {
		t.Fatalf("window = %+v", meta)
	}
}

// TestLogPagesBySequence: after_seq is the cursor, and has_more tells the client
// whether to ask again.
func TestLogPagesBySequence(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	for i := 1; i <= 10; i++ {
		if err := st.AppendLogs(context.Background(), "j1",
			[]LogLine{{Seq: int64(i), TS: nowMS(), Line: strings.Repeat("x", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	first, more, err := st.LogRange(context.Background(), "j1", 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 4 || !more || first[3].Seq != 4 {
		t.Fatalf("first page = %v more=%v", first, more)
	}
	next, more, err := st.LogRange(context.Background(), "j1", 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 4 || !more || next[0].Seq != 5 {
		t.Fatalf("second page = %v more=%v", next, more)
	}
	last, more, err := st.LogRange(context.Background(), "j1", 8, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(last) != 2 || more || last[1].Seq != 10 {
		t.Fatalf("last page = %v more=%v", last, more)
	}
}

// TestLogTruncatesALineToOneLine: an 8KB budget, cut on a rune boundary.
func TestLogTruncatesALineToOneLine(t *testing.T) {
	long := strings.Repeat("é", MaxLogLineBytes) // two bytes per rune
	got := TruncateLine(long)
	if len(got) > MaxLogLineBytes {
		t.Fatalf("line is %d bytes, budget %d", len(got), MaxLogLineBytes)
	}
	if !strings.HasSuffix(got, "(truncated)") {
		t.Fatalf("no marker: %q", got[len(got)-20:])
	}
	for i := range got {
		if !utf8Start(got[i]) && i > 0 && got[i-1]&0xC0 != 0xC0 {
			continue
		}
	}
	if strings.ContainsRune(got, 0xFFFD) {
		t.Fatal("the cut landed inside a rune")
	}
}

// TestLogRingDropsTheOldestAndSaysSo: past the budget the window moves forward,
// first_seq follows, and the job says it was truncated.
func TestLogRingDropsTheOldestAndSaysSo(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	// 6000 short lines: over the 5000-line budget, well under the byte budget.
	seq := int64(0)
	for batch := 0; batch < 120; batch++ {
		lines := make([]LogLine, 0, MaxLogBatch)
		for i := 0; i < MaxLogBatch; i++ {
			seq++
			lines = append(lines, LogLine{Seq: seq, TS: nowMS(), Line: "x"})
		}
		if err := st.AppendLogs(context.Background(), "j1", lines); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	meta, err := st.LogMeta(context.Background(), "j1")
	if err != nil {
		t.Fatal(err)
	}
	if !meta.Truncated {
		t.Fatal("6000 lines and the job does not say it was truncated")
	}
	if meta.FirstSeq <= 1 {
		t.Fatalf("first_seq = %d, the window never moved", meta.FirstSeq)
	}
	if meta.LastSeq != seq {
		t.Fatalf("last_seq = %d, want %d", meta.LastSeq, seq)
	}
	lines, _, err := st.LogRange(context.Background(), "j1", 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 || lines[0].Seq < meta.FirstSeq {
		t.Fatalf("page starts at %v, window starts at %d", lines, meta.FirstSeq)
	}
}

// TestLogRingRespectsTheByteBudget: 8KB lines × 200 is 1.6MB, over budget even
// though it is only 200 lines.
func TestLogRingRespectsTheByteBudget(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	line := strings.Repeat("y", 8<<10)
	seq := int64(0)
	for batch := 0; batch < 4; batch++ {
		lines := make([]LogLine, 0, MaxLogBatch)
		for i := 0; i < MaxLogBatch; i++ {
			seq++
			lines = append(lines, LogLine{Seq: seq, TS: nowMS(), Line: line})
		}
		if err := st.AppendLogs(context.Background(), "j1", lines); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	meta, err := st.LogMeta(context.Background(), "j1")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Bytes > MaxLogBytes {
		t.Fatalf("log is %d bytes, budget %d", meta.Bytes, MaxLogBytes)
	}
	if !meta.Truncated {
		t.Fatal("the byte budget trimmed rows but the job does not say so")
	}
}

// TestBatcherAssignsSequenceAndFlushes: one sequencer, no gaps, and Forget writes
// what is left.
func TestBatcherAssignsSequenceAndFlushes(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	b := NewLogBatcher(st, nil)
	// A line that already exists must not be numbered twice: the batcher asks the
	// store where it got to.
	if err := st.AppendLogs(context.Background(), "j1",
		[]LogLine{{Seq: 7, TS: nowMS(), Line: "already here"}}); err != nil {
		t.Fatal(err)
	}
	b.Append("j1", "info", "stdout", "first")
	b.Append("j1", "info", "stdout", "second")
	b.Forget("j1")
	lines, _, err := st.LogRange(context.Background(), "j1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(lines))
	}
	if lines[1].Seq != 8 || lines[2].Seq != 9 {
		t.Fatalf("sequence = %d,%d, want 8,9", lines[1].Seq, lines[2].Seq)
	}
}

var _ LogSink = (*Store)(nil)

// TestPurgeTakesTheLogWithTheJob: the storage budget is only real if the log goes
// when the job does.
func TestPurgeTakesTheLogWithTheJob(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "keep")
	seedJob(t, st, "old")
	for _, id := range []string{"keep", "old"} {
		if err := st.AppendLogs(context.Background(), id,
			[]LogLine{{Seq: 1, TS: nowMS(), Line: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	// Finish both in the past; only "old" is beyond the cutoff.
	ctx := context.Background()
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := st.Finish(ctx, "keep", StatusSucceeded, nil, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.Finish(ctx, "old", StatusSucceeded, nil, "", old); err != nil {
		t.Fatal(err)
	}
	if err := st.w.Exec(ctx, `UPDATE jobs SET finished_at = ? WHERE id = 'old'`, toMS(old)); err != nil {
		t.Fatal(err)
	}
	// keep=1 so the floor (newest N) does not save the old row: with the default
	// hundred and two jobs, "keep the newest hundred" is the whole table.
	n, err := st.PurgeFinished(ctx, time.Now().Add(-7*24*time.Hour), 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	if _, err := st.Get(ctx, "keep"); err != nil {
		t.Fatalf("the recent job was purged: %v", err)
	}
	lines, _, err := st.LogRange(ctx, "old", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("the purged job's log survived: %v", lines)
	}
}

// TestLogCapPlusTenPercent: the acceptance shape for M2-D — 5500 lines (cap +
// 10%) leaves exactly the newest 5000, and first_seq/truncated say where the
// window starts.
func TestLogCapPlusTenPercent(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	seq := int64(0)
	for batch := 0; batch < 110; batch++ {
		lines := make([]LogLine, 0, MaxLogBatch)
		for i := 0; i < MaxLogBatch; i++ {
			seq++
			lines = append(lines, LogLine{Seq: seq, TS: nowMS(), Line: "line"})
		}
		if err := st.AppendLogs(context.Background(), "j1", lines); err != nil {
			t.Fatalf("append %d: %v", batch, err)
		}
	}
	meta, err := st.LogMeta(context.Background(), "j1")
	if err != nil {
		t.Fatal(err)
	}
	if meta.FirstSeq != 501 || meta.LastSeq != 5500 || !meta.Truncated {
		t.Fatalf("window = first %d last %d truncated %v, want 501/5500/true",
			meta.FirstSeq, meta.LastSeq, meta.Truncated)
	}
	var count, bytes int64
	if err := st.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(line)),0) FROM job_logs WHERE job_id='j1'`).
		Scan(&count, &bytes); err != nil {
		t.Fatal(err)
	}
	if count != MaxLogLines || bytes != meta.Bytes {
		t.Fatalf("table count=%d bytes=%d, row says bytes=%d", count, bytes, meta.Bytes)
	}
}

// TestReconcileJobLogsFollowsTheTable: after a crash the row may describe rows
// that are not there. Reconcile rewrites it from the table, not the other way
// round.
func TestReconcileJobLogsFollowsTheTable(t *testing.T) {
	st, _ := newLogStore(t)
	seedJob(t, st, "j1")
	var lines []LogLine
	for i := int64(1); i <= 10; i++ {
		lines = append(lines, LogLine{Seq: i, TS: nowMS(), Line: "0123456789"})
	}
	if err := st.AppendLogs(context.Background(), "j1", lines); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE jobs SET log_bytes=999999, first_seq=7, log_truncated=1 WHERE id='j1'`); err != nil {
		t.Fatal(err)
	}
	if err := st.ReconcileJobLogs(context.Background()); err != nil {
		t.Fatal(err)
	}
	meta, err := st.LogMeta(context.Background(), "j1")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Bytes != 100 || meta.FirstSeq != 1 || meta.Truncated {
		t.Fatalf("after reconcile: bytes=%d first=%d truncated=%v, want 100/1/false",
			meta.Bytes, meta.FirstSeq, meta.Truncated)
	}
}
