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

func TestErrorLinesKeepsOnlyErrorLevels(t *testing.T) {
	lines := []string{
		`time=2026-11-27T01:14:42Z level=INFO msg="audit error=\"\" tool=system.info"`,
		`time=2026-11-27T01:12:18Z level=WARN msg="link down err=read: unexpected EOF"`,
		`2026/11/27 01:00:00 [error] 123#0: upstream timed out`,
		`2026/11/27 01:00:01 [warn] 123#0: using uninitialized "x" variable`,
		`2026/11/27 01:00:02 [notice] 123#0: signal process started`,
	}
	got := errorLines(lines)
	if len(got) != 3 {
		t.Fatalf("errorLines = %d lines, want 3: %+v", len(got), got)
	}
	for _, line := range got {
		if strings.Contains(line, "level=INFO") || strings.Contains(line, "[notice]") {
			t.Fatalf("healthy line kept: %s", line)
		}
	}
	if got := errorLines([]string{`level=INFO msg="all good"`}); len(got) != 0 {
		t.Fatalf("healthy window produced %d error lines", len(got))
	}
}

func TestSummaryReadsTheTailWindow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blog.access.log")
	body := strings.Join([]string{
		`127.0.0.1 - - [19/Nov/2026:09:00:00 +0000] "GET /old HTTP/1.1" 404 10 "-" "curl/8"`,
		`10.0.0.1 - - [19/Nov/2026:09:00:01 +0000] "GET /index?q=1 HTTP/1.1" 200 120 "-" "Mozilla/5.0"`,
		`10.0.0.2 - - [19/Nov/2026:10:00:01 +0000] "GET /index HTTP/1.1" 200 80 "-" "Mozilla/5.0"`,
		`not a combined log line`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Source{ID: "blog-access", Kind: KindFile, Path: path, Stream: "access"}
	got, err := summarizeSource(s, 2<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lines != 4 || got.Status["200"] != 2 || got.Status["404"] != 1 {
		t.Fatalf("summary = %+v", got)
	}
	if len(got.TopURLs) != 2 || got.TopURLs[0].Value != "/index" || got.TopURLs[0].Count != 2 {
		t.Fatalf("top urls = %+v", got.TopURLs)
	}
	if len(got.TopIPs) != 3 || len(got.Hours) != 2 || len(got.UserAgent) != 2 {
		t.Fatalf("top ips/hours/ua = %+v / %+v / %+v", got.TopIPs, got.Hours, got.UserAgent)
	}
}

func TestSummaryBoundsHighCardinalityKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "noisy.access.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(w,
			"10.0.%d.%d - - [19/Nov/2026:09:00:00 +0000] \"GET /p/%d HTTP/1.1\" 200 10 \"-\" \"agent/%d\"\n",
			i/256, i%256, i, i)
	}
	w.Flush()
	f.Close()

	got, err := summarizeSource(Source{ID: "noisy-access", Kind: KindFile, Path: path, Stream: "access"}, 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lines != 20000 {
		t.Fatalf("lines = %d, want 20000", got.Lines)
	}
	if len(got.TopURLs) != 20 || len(got.TopIPs) != 20 || len(got.UserAgent) != 20 {
		t.Fatalf("top lists must be capped: urls=%d ips=%d ua=%d",
			len(got.TopURLs), len(got.TopIPs), len(got.UserAgent))
	}
	if b := newBoundedCounter(maxCounterKeys); b.capacity != 256 {
		t.Fatalf("counter capacity = %d", b.capacity)
	}
}

func TestScanTailWindowSkipsPartialFirstLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	body := "first line\nsecond line\nthird line\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	count, err := scanTailWindow(path, int64(len("line\nsecond line\nthird line\n")), func(line string) {
		got = append(got, line)
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || len(got) != 2 || got[0] != "second line" || got[1] != "third line" {
		t.Fatalf("count=%d lines=%q", count, got)
	}
}

func TestSiteSourcesAreDiscoveredWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "blog.access.log"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{SiteLogDir: dir})
	found := false
	for _, source := range m.Sources() {
		if source.ID == "blog-access" && source.SiteID == "blog" && source.Stream == "access" {
			found = true
		}
	}
	if !found {
		t.Fatalf("site sources = %+v", m.Sources())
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

func TestJournalSinceAcceptsRFC3339(t *testing.T) {
	got, err := journalSince("2026-11-19T09:00:00Z")
	if err != nil {
		t.Fatalf("journalSince: %v", err)
	}
	if !strings.HasPrefix(got, "2026-11-19 ") || strings.ContainsAny(got, "TZ") {
		t.Fatalf("journalSince = %q, want local 'YYYY-MM-DD HH:MM:SS'", got)
	}
	if _, err := journalSince("2026-11-19T09:00:00Z --output=json"); err == nil {
		t.Fatal("journalSince accepted an option-shaped string")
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
	srv := httptest.NewServer(adminHandler(m))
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
