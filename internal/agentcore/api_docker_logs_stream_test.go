package agentcore

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeDockerLogArgs struct {
	id                 string
	tail               int
	timestamps, follow bool
	since              string
}

type fakeDockerLogs struct {
	apiDockerManager
	got   fakeDockerLogArgs
	lines []dockerctl.LogLine
	err   error
	block chan struct{}
	last  *fakeLogStream
}

func (f *fakeDockerLogs) LogsStream(ctx context.Context, id string, tail int,
	timestamps, follow bool, since string) (dockerLogStream, error) {
	f.got = fakeDockerLogArgs{
		id: id, tail: tail, timestamps: timestamps, follow: follow, since: since,
	}
	if f.err != nil {
		return nil, f.err
	}
	f.last = &fakeLogStream{ctx: ctx, lines: f.lines, block: f.block}
	return f.last, nil
}

type fakeLogStream struct {
	ctx    context.Context
	lines  []dockerctl.LogLine
	block  chan struct{}
	closed bool
}

func (s *fakeLogStream) Next() (dockerctl.LogLine, error) {
	if len(s.lines) > 0 {
		line := s.lines[0]
		s.lines = s.lines[1:]
		return line, nil
	}
	if s.block != nil {
		select {
		case <-s.ctx.Done():
			return dockerctl.LogLine{}, s.ctx.Err()
		case <-s.block:
		}
	}
	return dockerctl.LogLine{}, io.EOF
}

func (f *fakeLogStream) Close() error {
	f.closed = true
	return nil
}

func newDockerLogServer(t *testing.T, f *fakeDockerLogs) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = f
	return s
}

func TestDockerLogStreamFrames(t *testing.T) {
	f := &fakeDockerLogs{lines: []dockerctl.LogLine{
		{Stream: "stdout", Text: "hello"},
		{Stream: "stderr", Text: "oops", Truncated: true},
	}}
	s := newDockerLogServer(t, f)
	rec := apiGet(t, s, apiPathContainers+"/web/logs/stream",
		url.Values{"tail": {"25"}, "timestamps": {"1"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content-type = %q", got)
	}
	if f.got.id != "web" || f.got.tail != 25 || !f.got.timestamps || !f.got.follow {
		t.Fatalf("stream args = %+v", f.got)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"event: log", `"stream":"stdout"`, `"line":"hello"`,
		`"stream":"stderr"`, `"truncated":true`,
		"event: end", `"reason":"container_exit"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body is missing %q:\n%s", want, body)
		}
	}
	if !f.last.closed {
		t.Fatal("the daemon stream was not closed")
	}
}

func TestDockerLogStreamTailZeroAndFollowOff(t *testing.T) {
	f := &fakeDockerLogs{}
	s := newDockerLogServer(t, f)
	rec := apiGet(t, s, apiPathContainers+"/web/logs/stream",
		url.Values{"tail": {"0"}, "follow": {"0"}, "timestamps": {"0"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if f.got.tail != 0 || f.got.follow || f.got.timestamps {
		t.Fatalf("stream args = %+v", f.got)
	}
}

func TestDockerLogStreamRejectsBadArgs(t *testing.T) {
	s := newDockerLogServer(t, &fakeDockerLogs{})
	for _, q := range []url.Values{
		{"tail": {"5001"}},
		{"tail": {"-1"}},
		{"follow": {"maybe"}},
		{"timestamps": {"maybe"}},
	} {
		wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/logs/stream", q),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
}

func TestDockerLogStreamUnsupportedBackend(t *testing.T) {
	s := newDockerLogServer(t, nil)
	s.docker = &apiDockerManager{}
	wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/logs/stream", nil),
		http.StatusServiceUnavailable, protocol.CodeDockerUnsupported)
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathContainers+"/web/logs/stream",
		apiTestToken, ""), http.StatusMethodNotAllowed, "method_not_allowed")
}

// TestDockerLogStreamClosesOnCancel proves a disconnect ends the handler and
// the daemon stream instead of leaving a read behind.
func TestDockerLogStreamClosesOnCancel(t *testing.T) {
	f := &fakeDockerLogs{
		lines: []dockerctl.LogLine{{Stream: "stdout", Text: "first"}},
		block: make(chan struct{}),
	}
	s := newDockerLogServer(t, f)
	done := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.ServeHTTP(w, r)
		done <- struct{}{}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		srv.URL+apiPathContainers+"/web/logs/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(line, "event: log") {
		t.Fatalf("first frame = %q err=%v", line, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return after the client canceled")
	}
	if !f.last.closed {
		t.Fatal("the daemon stream stayed open after cancel")
	}
}

func TestDockerLogsReadPassesTimestamps(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerLogs{Container: "web", Logs: "x\n"}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathContainers+"/web/logs",
		url.Values{"tail": {"25"}, "timestamps": {"1"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); !call.Timestamps || call.Tail != 25 {
		t.Fatalf("request = %+v", call)
	}
}

// TestDockerLogStreamKeepAlive proves a silent follow still writes the SSE
// comment frame, which is what keeps a reverse proxy from closing the stream.
func TestDockerLogStreamKeepAlive(t *testing.T) {
	f := &fakeDockerLogs{block: make(chan struct{})}
	s := newDockerLogServer(t, f)
	s.dockerLogPing = 20 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet,
		srv.URL+apiPathContainers+"/web/logs/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	line := readTestLine(t, bufio.NewReader(resp.Body))
	if line != ": keepalive" {
		t.Fatalf("first frame = %q, want the keepalive comment", line)
	}
}

func readTestLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	type readResult struct {
		line string
		err  error
	}
	out := make(chan readResult, 1)
	rt.Go("docker-log-stream-test-read", func(context.Context) {
		line, err := r.ReadString('\n')
		out <- readResult{line: line, err: err}
	})
	select {
	case res := <-out:
		if res.err != nil {
			t.Fatalf("read frame: %v", res.err)
		}
		return strings.TrimRight(res.line, "\n")
	case <-time.After(2 * time.Second):
		t.Fatal("no SSE frame arrived")
		return ""
	}
}

// TestDockerLogStreamSinceCursor proves a reconnect cursor reaches the daemon
// and that the timestamp is published as a data field, so the browser can send
// the same value back without parsing the line itself.
func TestDockerLogStreamSinceCursor(t *testing.T) {
	const ts = "2026-12-09T17:00:00.123456789Z"
	f := &fakeDockerLogs{lines: []dockerctl.LogLine{
		{Stream: "stdout", Text: ts + " hello"},
	}}
	s := newDockerLogServer(t, f)
	rec := apiGet(t, s, apiPathContainers+"/web/logs/stream", url.Values{
		"tail": {"0"}, "timestamps": {"1"}, "since": {ts},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if f.got.since != ts {
		t.Fatalf("since = %q, want %q", f.got.since, ts)
	}
	body := rec.Body.String()
	for _, want := range []string{`"ts":"` + ts + `"`, `"line":"` + ts + ` hello"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body is missing %q:\n%s", want, body)
		}
	}
}

func TestDockerLogStreamRejectsBadSince(t *testing.T) {
	s := newDockerLogServer(t, &fakeDockerLogs{})
	for _, q := range []url.Values{
		{"since": {"yesterday"}},
		{"since": {"2026-12-09T17:00:00Z extra"}},
		{"since": {strings.Repeat("9", dockerLogCursorMax+1)}},
	} {
		wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/logs/stream", q),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
}
