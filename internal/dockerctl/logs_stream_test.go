package dockerctl

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/rt"
)

func writeStreamFrame(w http.ResponseWriter, kind byte, text string) {
	var header [8]byte
	header[0] = kind
	binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
	_, _ = w.Write(header[:])
	_, _ = io.WriteString(w, text)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func TestLogsStreamDemuxFollowAndTimestamps(t *testing.T) {
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("follow") != "1" || q.Get("timestamps") != "1" ||
			q.Get("tail") != "7" || q.Get("stdout") != "1" || q.Get("stderr") != "1" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		writeStreamFrame(w, 1, "2026-12-09T17:00:00Z hello\n")
		writeStreamFrame(w, 2, "2026-12-09T17:00:01Z oops\n")
	})
	stream, err := client.LogsStream(context.Background(), "web", 7, true, true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	first, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	second, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if first.Stream != "stdout" || !strings.Contains(first.Text, "hello") {
		t.Fatalf("first = %+v", first)
	}
	if second.Stream != "stderr" || !strings.Contains(second.Text, "oops") {
		t.Fatalf("second = %+v", second)
	}
	if _, err := stream.Next(); err != io.EOF {
		t.Fatalf("after the container exited: %v", err)
	}
	if len(fake.requests) == 0 {
		t.Fatal("no request reached the daemon")
	}
}

func TestLogsStreamRawTTY(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tty one\ntty two\n")
	})
	stream, err := client.LogsStream(context.Background(), "web", 50, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	for _, want := range []string{"tty one", "tty two"} {
		line, err := stream.Next()
		if err != nil || line.Text != want || line.Stream != "stdout" {
			t.Fatalf("line = %+v err=%v, want %q", line, err, want)
		}
	}
	if _, err := stream.Next(); err != io.EOF {
		t.Fatalf("end = %v", err)
	}
}

func TestLogsStreamBoundsOneLine(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStreamFrame(w, 1, strings.Repeat("x", 100<<10))
	})
	stream, err := client.LogsStream(context.Background(), "web", 10, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	line, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !line.Truncated || len(line.Text) != logStreamLineMax {
		t.Fatalf("line len=%d truncated=%v, want %d/true", len(line.Text), line.Truncated, logStreamLineMax)
	}
}

// TestLogsStreamIsIncremental proves the first line is delivered while the
// daemon is still holding the response open: no whole-body buffering.
func TestLogsStreamIsIncremental(t *testing.T) {
	gate := make(chan struct{})
	release := make(chan struct{})
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		close(gate)
		writeStreamFrame(w, 1, "first\n")
		<-release
		writeStreamFrame(w, 1, "second\n")
	})
	stream, err := client.LogsStream(context.Background(), "web", 10, false, true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	select {
	case <-gate:
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon request never started")
	}
	line, err := stream.Next()
	if err != nil || line.Text != "first" {
		t.Fatalf("first line = %+v err=%v", line, err)
	}
	close(release)
	line, err = stream.Next()
	if err != nil || line.Text != "second" {
		t.Fatalf("second line = %+v err=%v", line, err)
	}
}

func TestLogsStreamCancelClosesRead(t *testing.T) {
	started := make(chan struct{})
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStreamFrame(w, 1, "one\n")
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.LogsStream(ctx, "web", 10, false, true, "")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	<-started
	if _, err := stream.Next(); err != nil {
		t.Fatalf("first line: %v", err)
	}
	cancel()
	done := make(chan error, 1)
	rt.Go("dockerctl-logstream-cancel", func(context.Context) {
		_, err := stream.Next()
		done <- err
	})
	select {
	case err := <-done:
		if err == nil || err == io.EOF {
			t.Fatalf("canceled read = %v, want an error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled read did not return")
	}
}

// TestLogsStreamRealDocker is opt-in: it needs a container that already exists
// (the E2E runner names one) and never creates or removes anything itself.
func TestLogsStreamRealDocker(t *testing.T) {
	name := strings.TrimSpace(os.Getenv("SAOPANEL_DOCKER_E2E_CONTAINER"))
	if name == "" {
		t.Skip("set SAOPANEL_DOCKER_E2E_CONTAINER to a disposable container name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	follow := os.Getenv("SAOPANEL_DOCKER_E2E_FOLLOW") == "1"
	client := NewClient(Options{})
	stream, err := client.LogsStream(ctx, name, 20, true, follow, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	lines := 0
	for {
		line, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if line.Stream != "stdout" && line.Stream != "stderr" {
			t.Fatalf("stream = %q", line.Stream)
		}
		lines++
		if follow && lines >= 3 {
			break
		}
	}
	if lines == 0 {
		t.Fatal("the real daemon returned no lines")
	}
	t.Logf("read %d real Docker log lines", lines)
}

// TestLogsStreamReturnsBeforeOutput pins the lazy framing detection: a quiet
// container must still let the HTTP handler send its 200 and headers.
func TestLogsStreamReturnsBeforeOutput(t *testing.T) {
	started := make(chan struct{})
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stream, err := client.LogsStream(ctx, "web", 0, true, true, "")
	if err != nil {
		t.Fatalf("open against a quiet container: %v", err)
	}
	<-started
	_ = stream.Close()
}

// TestLogsStreamSinceCursor proves a resume sends ?since= and, for tail=0,
// omits ?tail=: the daemon treats tail and since as exclusive, so sending
// tail=0 would skip the history the cursor asks to replay.
func TestLogsStreamSinceCursor(t *testing.T) {
	const ts = "2026-12-09T17:00:00.123456789Z"
	got := make(chan url.Values, 1)
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Query()
		w.WriteHeader(http.StatusOK)
	})
	ctx := context.Background()
	stream, err := client.LogsStream(ctx, "web", 0, true, true, ts)
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Close()
	q := <-got
	want := dockerSince(ts)
	if q.Get("since") != want {
		t.Fatalf("since = %q, want the daemon form %q", q.Get("since"), want)
	}
	if _, present := q["tail"]; present {
		t.Fatalf("tail must be omitted with a cursor: %s", q.Encode())
	}
	if q.Get("timestamps") != "1" || q.Get("follow") != "1" {
		t.Fatalf("query = %s", q.Encode())
	}

	stream, err = client.LogsStream(ctx, "web", 7, true, true, ts)
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Close()
	q = <-got
	if q.Get("tail") != "7" || q.Get("since") != want {
		t.Fatalf("explicit tail with cursor = %s", q.Encode())
	}
}

// TestLogsStreamRealDockerSince is opt-in like the follow test. It proves the
// cursor the browser sends (RFC3339Nano) is converted to the daemon's numeric
// since form and that Docker replays inclusively from that timestamp: the first
// replayed line is the boundary line the UI deduplicates.
func TestLogsStreamRealDockerSince(t *testing.T) {
	name := strings.TrimSpace(os.Getenv("SAOPANEL_DOCKER_E2E_CONTAINER"))
	if name == "" {
		t.Skip("set SAOPANEL_DOCKER_E2E_CONTAINER to a disposable container name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := NewClient(Options{})

	readAll := func(stream *LogStream) []LogLine {
		t.Helper()
		var out []LogLine
		for {
			line, err := stream.Next()
			if err == io.EOF {
				return out
			}
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, line)
		}
	}
	stream, err := client.LogsStream(ctx, name, 20, true, false, "")
	if err != nil {
		t.Fatal(err)
	}
	lines := readAll(stream)
	_ = stream.Close()
	if len(lines) == 0 {
		t.Skip("the container has no historical lines")
	}
	cursor := strings.TrimSpace(lines[len(lines)-1].Text)
	if cut := strings.IndexByte(cursor, ' '); cut > 0 {
		cursor = cursor[:cut]
	}
	if _, err := time.Parse(time.RFC3339Nano, cursor); err != nil {
		t.Fatalf("last line has no timestamp cursor: %q", cursor)
	}

	replay, err := client.LogsStream(ctx, name, 0, true, false, cursor)
	if err != nil {
		t.Fatal(err)
	}
	got := readAll(replay)
	_ = replay.Close()
	if len(got) == 0 {
		t.Fatal("a since cursor returned no boundary line")
	}
	if !strings.HasPrefix(got[0].Text, cursor+" ") {
		t.Fatalf("first replay line = %q, want the boundary line %q", got[0].Text, cursor)
	}
}

// TestLogsStreamKeepsEmptyLines pins the blank line: a newline with nothing
// before it is real output (stack traces, script spacing) and the stream view
// must show exactly what the JSON tail view shows.
func TestLogsStreamKeepsEmptyLines(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStreamFrame(w, 1, "a\n\nb\n")
	})
	stream, err := client.LogsStream(context.Background(), "web", 0, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	var got []string
	for {
		line, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, line.Text)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "" || got[2] != "b" {
		t.Fatalf("blank line dropped: %q", got)
	}
}
