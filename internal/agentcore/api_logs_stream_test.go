package agentcore

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sseFrame is the part of an event frame the log stream asserts on. A comment
// frame (": ping") has no event and is skipped by the reader.
type sseFrame struct{ ID, Event, Data string }

// streamFixture is a real loopback agent with one log source, plus the handler
// exit signal: ServeHTTP returning is how a test proves the stream (and its
// tickers) ended instead of leaking.
type streamFixture struct {
	*fileFixture
	url  string
	done chan struct{}
}

func newStreamFixture(t *testing.T) *streamFixture {
	t.Helper()
	fx := newFileFixture(t)
	done := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fx.s.ServeHTTP(w, r)
		done <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	return &streamFixture{fileFixture: fx, url: srv.URL, done: done}
}

// open streams one source. The request context is canceled by the cleanup, so a
// test that returns early still closes the connection and unblocks the reader.
func (fx *streamFixture) open(t *testing.T, query string) (*http.Response, <-chan sseFrame, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fx.url+apiPathLogsTailStream+"?"+query, nil)
	if err != nil {
		cancel()
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open stream: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	return resp, sseFrames(resp.Body), cancel
}

// sseFrames decodes frames as the handler flushes them. It ends when the body
// does, which is what the disconnect test waits for.
func sseFrames(body io.Reader) <-chan sseFrame {
	out := make(chan sseFrame, 16)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(body)
		var cur sseFrame
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if cur.Event != "" {
					out <- cur
				}
				cur = sseFrame{}
				continue
			}
			switch {
			case strings.HasPrefix(line, "id: "):
				cur.ID = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				cur.Event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.Data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return out
}

func nextLogFrame(t *testing.T, frames <-chan sseFrame) sseFrame {
	t.Helper()
	select {
	case f, ok := <-frames:
		if !ok {
			t.Fatal("the stream ended before the expected frame")
		}
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a stream frame")
		return sseFrame{}
	}
}

// decodeLinesFrame checks the frame is a `lines` event whose id agrees with the
// payload, then returns the payload.
func decodeLinesFrame(t *testing.T, f sseFrame) logLinesFrame {
	t.Helper()
	if f.Event != "lines" {
		t.Fatalf("event = %q, want lines (%+v)", f.Event, f)
	}
	var out logLinesFrame
	if err := json.Unmarshal([]byte(f.Data), &out); err != nil {
		t.Fatalf("frame data is not a lines payload: %v (%s)", err, f.Data)
	}
	if f.ID != strconv.FormatInt(out.Offset, 10) {
		t.Fatalf("id = %q, offset = %d", f.ID, out.Offset)
	}
	return out
}

func checkStreamHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream; charset=utf-8",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

func appendLog(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open log for append: %v", err)
	}
	if _, err := f.WriteString(line); err != nil {
		_ = f.Close()
		t.Fatalf("append log: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close log: %v", err)
	}
}

// TestLogTailStreamInitialThenFollow is the whole contract in one connection:
// the first frame is the 200-line tail, a later frame is only the appended text,
// and a client disconnect ends the handler.
func TestLogTailStreamInitialThenFollow(t *testing.T) {
	fx := newStreamFixture(t)
	const body = "one\ntwo\nthree\n"
	logPath := filepath.Join(fx.root, "log", "sites", "site.log")

	resp, frames, cancel := fx.open(t, "source=site%3Asite.log&offset=0")
	checkStreamHeaders(t, resp)

	first := decodeLinesFrame(t, nextLogFrame(t, frames))
	if first.Offset != int64(len(body)) {
		t.Fatalf("tail offset = %d, want %d", first.Offset, len(body))
	}
	if len(first.Lines) != 3 || first.Lines[0] != "one" || first.Lines[2] != "three" {
		t.Fatalf("tail lines = %v", first.Lines)
	}

	appendLog(t, logPath, "four\n")
	next := decodeLinesFrame(t, nextLogFrame(t, frames))
	if next.Offset != int64(len(body)+len("four\n")) {
		t.Fatalf("follow offset = %d, want %d", next.Offset, len(body)+len("four\n"))
	}
	if len(next.Lines) != 1 || next.Lines[0] != "four" {
		t.Fatalf("follow lines = %v, want [four]", next.Lines)
	}

	cancel()
	select {
	case <-fx.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the handler did not return after the client disconnected")
	}
}

// TestLogTailStreamResumesFromOffset pins that an explicit offset is not
// re-tailed: a reconnecting client only receives what it has not seen.
func TestLogTailStreamResumesFromOffset(t *testing.T) {
	fx := newStreamFixture(t)
	_, frames, _ := fx.open(t, "source=site%3Asite.log&offset=8")

	frame := decodeLinesFrame(t, nextLogFrame(t, frames))
	if frame.Offset != 14 || len(frame.Lines) != 1 || frame.Lines[0] != "three" {
		t.Fatalf("resumed frame = %+v", frame)
	}
}

// TestLogTailStreamTailsAgainAfterRotation covers copytruncate: the path is now
// shorter than the client's offset, so the stream restarts from a fresh tail.
func TestLogTailStreamTailsAgainAfterRotation(t *testing.T) {
	fx := newStreamFixture(t)
	logPath := filepath.Join(fx.root, "log", "sites", "site.log")
	_, frames, _ := fx.open(t, "source=site%3Asite.log&offset=0")

	if first := decodeLinesFrame(t, nextLogFrame(t, frames)); first.Offset != 14 {
		t.Fatalf("tail offset = %d, want 14", first.Offset)
	}
	writeFixture(t, logPath, "rotated\n", 0o644)

	next := decodeLinesFrame(t, nextLogFrame(t, frames))
	if next.Offset != int64(len("rotated\n")) {
		t.Fatalf("offset after rotation = %d, want %d", next.Offset, len("rotated\n"))
	}
	if len(next.Lines) != 1 || next.Lines[0] != "rotated" {
		t.Fatalf("lines after rotation = %v", next.Lines)
	}
}

// TestLogTailStreamFrameBound pins the 64 KiB ceiling: a tail of pathological
// lines (every byte escaping to six) is split rather than written as one frame.
func TestLogTailStreamFrameBound(t *testing.T) {
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = strings.Repeat("\x00", logStreamLineMax)
	}
	rec := httptest.NewRecorder()
	if err := writeLogLines(rec, http.NewResponseController(rec), 1, lines); err != nil {
		t.Fatalf("writeLogLines: %v", err)
	}
	frames := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n\n"), "\n\n")
	if len(frames) < 2 {
		t.Fatalf("one frame carried %d bytes, want the tail split", rec.Body.Len())
	}
	for _, frame := range frames {
		if len(frame) > logStreamMaxFrame {
			t.Fatalf("frame is %d bytes, over the %d bound", len(frame), logStreamMaxFrame)
		}
	}
}

func TestLogTailStreamUnknownSource(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiGet(t, fx.s, apiPathLogsTailStream, url.Values{"source": {"site:nope.log"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "log_source_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q, want JSON before the stream starts", ct)
	}
	if strings.Contains(rec.Body.String(), fx.root) {
		t.Fatalf("response leaks the data root: %s", rec.Body)
	}
}

func TestLogTailStreamRejectsBadOffset(t *testing.T) {
	fx := newFileFixture(t)
	for _, raw := range []string{"-1", "abc", "1.5", "99999999999999999999"} {
		q := url.Values{"source": {"site:site.log"}, "offset": {raw}}
		rec := apiGet(t, fx.s, apiPathLogsTailStream, q)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("offset %q: status = %d, want 422", raw, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "args_invalid" {
			t.Fatalf("offset %q: envelope = %+v", raw, env)
		}
	}
}

func TestLogTailStreamAuthAndMethod(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathLogsTailStream+"?source=site%3Asite.log", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
	for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, fx.s, method, apiPathLogsTailStream+"?source=site%3Asite.log", apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", method, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s: envelope = %+v", method, env)
		}
	}
}

// TestLogTailStreamFailClosedWithoutRoot keeps the stream behind the same
// policy gate as the non-streaming log reads.
func TestLogTailStreamFailClosedWithoutRoot(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathLogsTailStream+"?source=site%3Asite.log", apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable || envelopeOf(t, rec).Error.Code != "unavailable" {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
}
