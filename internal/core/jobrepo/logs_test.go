package jobrepo_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"saopanel/internal/core/jobrepo"
)

func TestAppendLogSequenceAndPaging(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))

	var appended []time.Time
	for i, line := range []string{"one", "two", "three"} {
		appended = append(appended, clk.Now())
		seq, err := r.AppendLog(ctx, "j1", "", "", line)
		if err != nil {
			t.Fatalf("append %q: %v", line, err)
		}
		if seq != int64(i+1) {
			t.Fatalf("append %q seq = %d, want %d", line, seq, i+1)
		}
		clk.Advance(time.Second)
	}

	lines, err := r.Logs(ctx, "j1", 0, 10)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(lines) != 3 || lines[0].Line != "one" || lines[2].Line != "three" {
		t.Fatalf("logs = %+v, want one/two/three", lines)
	}
	if lines[0].Level != "info" || lines[0].Stream != "stdout" {
		t.Errorf("defaults level/stream = %q/%q, want info/stdout",
			lines[0].Level, lines[0].Stream)
	}
	if !lines[1].TS.Equal(appended[1]) {
		t.Errorf("line 2 ts = %v, want its append time %v", lines[1].TS, appended[1])
	}

	page, err := r.Logs(ctx, "j1", 1, 1)
	if err != nil || len(page) != 1 || page[0].Seq != 2 {
		t.Fatalf("after 1 = %+v/%v, want just seq 2", page, err)
	}
	tail, err := r.Logs(ctx, "j1", 3, 10)
	if err != nil || len(tail) != 0 {
		t.Fatalf("after 3 = %+v/%v, want an empty page", tail, err)
	}

	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.LogBytes != int64(len("one")+len("two")+len("three")) {
		t.Errorf("log_bytes = %d, want %d", got.LogBytes, len("one")+len("two")+len("three"))
	}
	if got.FirstSeq != 1 || got.LogTruncated {
		t.Errorf("window = first %d truncated %v, want 1/false", got.FirstSeq, got.LogTruncated)
	}

	wantErr(t, appendTo(r, ctx, "missing", "x"), jobrepo.ErrNotFound)
	_, err = r.Logs(ctx, "missing", 0, 10)
	wantErr(t, err, jobrepo.ErrNotFound)
}

func appendTo(r *jobrepo.Repo, ctx context.Context, id, line string) error {
	_, err := r.AppendLog(ctx, id, "info", "stdout", line)
	return err
}

func TestAppendLogTruncatesOneLongLine(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))

	long := strings.Repeat("é", jobrepo.MaxLogLineBytes)
	if _, err := r.AppendLog(ctx, "j1", "error", "stderr", long); err != nil {
		t.Fatalf("append long line: %v", err)
	}
	lines, err := r.Logs(ctx, "j1", 0, 10)
	if err != nil || len(lines) != 1 {
		t.Fatalf("logs = %+v/%v, want one line", lines, err)
	}
	got := lines[0]
	if len(got.Line) > jobrepo.MaxLogLineBytes {
		t.Errorf("stored line = %d bytes, budget %d", len(got.Line), jobrepo.MaxLogLineBytes)
	}
	if !strings.HasSuffix(got.Line, "(truncated)") {
		t.Errorf("line does not say it was truncated: %q", got.Line)
	}
	if !utf8.ValidString(got.Line) {
		t.Error("the cut landed inside a rune")
	}
}

func TestLogRingKeepsTwoThousandLines(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))

	for i := 0; i < jobrepo.MaxLogLines+5; i++ {
		if _, err := r.AppendLog(ctx, "j1", "", "", "x"); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !got.LogTruncated || got.FirstSeq != 6 {
		t.Errorf("window = first %d truncated %v, want 6/true", got.FirstSeq, got.LogTruncated)
	}
	if got.LogBytes != jobrepo.MaxLogLines {
		t.Errorf("log_bytes = %d, want %d", got.LogBytes, jobrepo.MaxLogLines)
	}
	if n := countRows(t, db, `SELECT COUNT(1) FROM job_logs WHERE job_id = 'j1'`); n != jobrepo.MaxLogLines {
		t.Errorf("rows = %d, want %d", n, jobrepo.MaxLogLines)
	}
	lines, err := r.Logs(ctx, "j1", 0, 5)
	if err != nil || len(lines) != 5 || lines[0].Seq != 6 {
		t.Fatalf("first page = %+v/%v, want five lines from seq 6", lines, err)
	}
}

func TestLogRingRespectsByteBudget(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, sampleJob("j1"))

	line := strings.Repeat("y", jobrepo.MaxLogLineBytes)
	for i := 0; i < 150; i++ {
		if _, err := r.AppendLog(ctx, "j1", "", "", line); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	got, err := r.Get(ctx, "j1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.LogBytes > jobrepo.MaxLogBytes {
		t.Fatalf("log_bytes = %d, budget %d", got.LogBytes, jobrepo.MaxLogBytes)
	}
	if !got.LogTruncated || got.FirstSeq <= 1 {
		t.Errorf("window = first %d truncated %v, want a moved window", got.FirstSeq, got.LogTruncated)
	}
	rows := countRows(t, db, `SELECT COUNT(1) FROM job_logs WHERE job_id = 'j1'`)
	if int64(rows)*int64(len(line)) != got.LogBytes || rows >= 150 {
		t.Errorf("rows = %d bytes = %d, want a byte-trimmed window", rows, got.LogBytes)
	}
	first, err := r.Logs(ctx, "j1", 0, 1)
	if err != nil || len(first) != 1 || first[0].Seq != got.FirstSeq {
		t.Fatalf("first retained line = %+v/%v, want seq %d", first, err, got.FirstSeq)
	}
}
