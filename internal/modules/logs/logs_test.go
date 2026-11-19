package logs

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, lines int, payload string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for i := 0; i < lines; i++ {
		fmt.Fprintf(w, "2026-11-19T09:%02d:%02d INFO request %d %s\n", (i/60)%60, i%60, i, payload)
	}
	w.Flush()
	f.Close()
	return path
}

func TestTailFileReadsOnlyTheTail(t *testing.T) {
	path := writeLog(t, 20000, strings.Repeat("x", 100))
	lines, size, err := tailFile(path, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 200 {
		t.Fatalf("lines = %d, want 200", len(lines))
	}
	info, _ := os.Stat(path)
	if size != info.Size() {
		t.Fatalf("offset = %d, want %d", size, info.Size())
	}
	if !strings.Contains(lines[199], "request 19999") {
		t.Fatalf("last line = %q", lines[199])
	}
}

func TestReadFromIsIncremental(t *testing.T) {
	path := writeLog(t, 10, "first")
	lines, offset, err := tailFile(path, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 10 {
		t.Fatalf("lines = %d", len(lines))
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintln(f, "2026-11-19T10:00:00 INFO appended")
	f.Close()

	more, next, err := readFrom(path, offset)
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 1 || !strings.Contains(more[0], "appended") || next <= offset {
		t.Fatalf("more = %v next = %d offset = %d", more, next, offset)
	}
	more, _, _ = readFrom(path, next)
	if len(more) != 0 {
		t.Fatalf("second read returned %d lines", len(more))
	}
}

func TestAggregateGroupsByFingerprint(t *testing.T) {
	lines := []string{
		"2026-11-19T09:00:00 ERROR dial 10.0.0.1:80: timeout after 30s",
		"2026-11-19T09:00:01 ERROR dial 10.0.0.2:80: timeout after 30s",
		"2026-11-19T09:00:02 ERROR dial 10.0.0.3:80: timeout after 31s",
		"2026-11-19T09:00:03 INFO ok",
	}
	b := aggregate(lines, 10)
	if len(b) != 2 {
		t.Fatalf("buckets = %d, want 2: %+v", len(b), b)
	}
	if b[0].Count != 3 {
		t.Fatalf("top bucket = %+v, want 3 occurrences", b[0])
	}
}

func TestJournalArgsAreFixed(t *testing.T) {
	args, err := journalArgs("saopanel", "2026-11-19 09:00:00", 200)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--no-pager", "--output=short-iso", "-n", "200", "--since=2026-11-19 09:00:00", "-u", "saopanel"}
	if strings.Join(args, "|") != strings.Join(want, "|") {
		t.Fatalf("args = %v, want %v", args, want)
	}
	if _, err := journalArgs("", "--output=json", 10); err == nil {
		t.Fatal("an option-shaped since must be rejected")
	}
	if _, err := journalArgs("", "x; rm -rf /", 10); err == nil {
		t.Fatal("shell metacharacters must be rejected")
	}
}

// TestTailStreamsIncrementally is acceptance item 5 at the transport level:
// first screen is the tail, appends arrive as new events, no full re-read.
func TestTailStreamsIncrementally(t *testing.T) {
	path := writeLog(t, 500, "boot")
	m := New(Deps{})
	if err := m.AddSource(Source{ID: "app", Title: "app", Kind: KindFile, Path: path}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m.HTTP())
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/tail?source=app", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)

	first := readEvent(t, reader)
	if len(first.Lines) != 200 {
		t.Fatalf("first event carries %d lines, want 200", len(first.Lines))
	}
	if !strings.Contains(first.Lines[199], "request 499") {
		t.Fatalf("last line = %q", first.Lines[199])
	}

	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintln(f, "2026-11-19T11:11:11 INFO appended-while-tailing")
	f.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("appended line never arrived")
		default:
		}
		ev := readEvent(t, reader)
		for _, line := range ev.Lines {
			if strings.Contains(line, "appended-while-tailing") {
				return
			}
		}
	}
}

type tailEvent struct {
	Offset int64    `json:"offset"`
	Lines  []string `json:"lines"`
}

func readEvent(t *testing.T, r *bufio.Reader) tailEvent {
	t.Helper()
	var data string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read event: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(strings.TrimSpace(line), "data: ")
		}
		if line == "\n" {
			break
		}
	}
	var ev tailEvent
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatalf("parse event %q: %v", data, err)
	}
	return ev
}
