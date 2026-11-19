package ai

// End-to-end tests for POST /chat: a real SQLite database, a real provider
// service with an encrypted key, and a fake upstream. The fake upstream is the
// only stub, because the stream parsing is what these tests are not about.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/ai/provider"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/sse"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

const testKey = "sk-live-ABCDEFGHIJKLMNOP5678"

// upstream is a scripted OpenAI-compatible endpoint that counts requests.
type upstream struct {
	*httptest.Server
	hits atomic.Int64
	// headers records the last Authorization header, so a test can prove the
	// key was sent upstream and never into a log line.
	lastAuth atomic.Value
}

func newUpstream(t *testing.T, handler http.HandlerFunc) *upstream {
	t.Helper()
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.lastAuth.Store(r.Header.Get("Authorization"))
		handler(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func streamOK(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher := w.(http.Flusher)
	for _, f := range []string{
		`{"choices":[{"delta":{"content":"负载"}}]}`,
		`{"choices":[{"delta":{"content":"正常"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`,
		`[DONE]`,
	} {
		fmt.Fprintf(w, "data: %s\n\n", f)
		flusher.Flush()
	}
}

// recordingSink keeps audit events as JSON lines so a test can assert their
// fields without a logger.
type recordingSink struct{ buf *bytes.Buffer }

func (r *recordingSink) Emit(_ context.Context, ev audit.Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	r.buf.Write(b)
	r.buf.WriteByte('\n')
}

func setSink(t *testing.T, s audit.Sink) {
	t.Helper()
	audit.SetSink(s)
	t.Cleanup(func() { audit.SetSink(nil) })
}

type harness struct {
	module *Module
	logs   *bytes.Buffer
	srv    *httptest.Server
}

func newHarness(t *testing.T, up string) *harness {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), dir+"/test.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("writer.Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)

	prov, err := provider.New(provider.Options{DB: db.SQL(), Writer: w, DataDir: dir})
	if err != nil {
		t.Fatalf("provider.New: %v", err)
	}
	if up != "" {
		if _, err := prov.Save(ctx, provider.Save{
			Kind: provider.KindOpenAI, BaseURL: up, Model: "test-model", Key: testKey,
		}); err != nil {
			t.Fatalf("provider.Save: %v", err)
		}
	}
	logs := &bytes.Buffer{}
	mod := New(Deps{
		Providers: prov,
		Policy:    policy.New(policy.Options{}),
		Streams:   sse.NewHub(),
		Logger:    slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Retry:     time.Millisecond,
	})
	h := &harness{module: mod, logs: logs}
	h.srv = httptest.NewServer(mod.HTTP())
	t.Cleanup(func() {
		h.srv.Close()
		cancel()
		w.Close()
		db.Close()
	})
	return h
}

// post sends a chat turn and returns the raw SSE body.
func (h *harness) post(t *testing.T, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(h.srv.URL+"/chat", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return resp.StatusCode, string(raw)
}

// events splits an SSE body into (name, data) pairs.
func events(t *testing.T, body string) [][2]string {
	t.Helper()
	var out [][2]string
	var name string
	for _, line := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			out = append(out, [2]string{name, strings.TrimPrefix(line, "data: ")})
		}
	}
	return out
}

func findEvent(t *testing.T, evs [][2]string, name string) [2]string {
	t.Helper()
	for _, ev := range evs {
		if ev[0] == name {
			return ev
		}
	}
	t.Fatalf("no %s event in %v", name, evs)
	return [2]string{}
}

// TestChatStreamsDeltasAndDone is acceptance item 1: delta arrives, done
// carries usage, and the upstream saw the decrypted key.
func TestChatStreamsDeltasAndDone(t *testing.T) {
	up := newUpstream(t, streamOK)
	h := newHarness(t, up.URL)

	status, body := h.post(t, `{"message":"服务器为什么 502"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := strings.Contains(body, "event: delta"); !ct {
		t.Fatalf("no delta event: %s", body)
	}
	evs := events(t, body)
	if d := findEvent(t, evs, EventDelta); !strings.Contains(d[1], "负载") {
		t.Fatalf("first delta = %s", d[1])
	}
	var done donePayload
	if err := json.Unmarshal([]byte(findEvent(t, evs, EventDone)[1]), &done); err != nil {
		t.Fatalf("done payload: %v", err)
	}
	if done.Usage.Total != 14 || done.FinishReason != "stop" || done.Model != "test-model" {
		t.Fatalf("done = %+v", done)
	}
	if auth, _ := up.lastAuth.Load().(string); auth != "Bearer "+testKey {
		t.Fatalf("upstream Authorization = %q", auth)
	}
	// The key goes upstream and nowhere else.
	if strings.Contains(body, testKey) || strings.Contains(h.logs.String(), testKey) {
		t.Fatal("the plaintext key appeared in the response or the log")
	}
}

// TestChatToolCallIsPassedThrough: this milestone does not execute tools, it
// forwards the request the model made.
func TestChatToolCallIsPassedThrough(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\","+
			"\"function\":{\"name\":\"file.read\",\"arguments\":\"{\\\"path\\\":\\\"/var/www/a\\\"}\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	h := newHarness(t, up.URL)

	_, body := h.post(t, `{"message":"读一下 /var/www/a"}`)
	evs := events(t, body)
	var call toolPayload
	if err := json.Unmarshal([]byte(findEvent(t, evs, EventTool)[1]), &call); err != nil {
		t.Fatalf("tool_call payload: %v", err)
	}
	if call.Name != "file.read" || !strings.Contains(string(call.Args), "/var/www/a") {
		t.Fatalf("tool_call = %+v", call)
	}
	if findEvent(t, evs, EventDone)[1] == "" {
		t.Fatal("done missing after a tool call")
	}
	// No approval event this round: nothing was executed, so nothing to approve.
	for _, ev := range evs {
		if ev[0] == EventApprov {
			t.Fatal("approval_required must not be emitted before the loop exists")
		}
	}
}

// TestUnauthorizedIsNotRetried is acceptance item 3: one request, one
// provider_unauthorized error, no second attempt.
func TestUnauthorizedIsNotRetried(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
	})
	h := newHarness(t, up.URL)

	_, body := h.post(t, `{"message":"hi"}`)
	var payload errorPayload
	if err := json.Unmarshal([]byte(findEvent(t, events(t, body), EventError)[1]), &payload); err != nil {
		t.Fatalf("error payload: %v", err)
	}
	if payload.Code != "provider_unauthorized" {
		t.Fatalf("code = %q", payload.Code)
	}
	if n := up.hits.Load(); n != 1 {
		t.Fatalf("upstream hits = %d, want 1 (no retry on 401)", n)
	}
}

// TestRateLimitedCarriesRetryAfter: 429 is not retried but tells the UI when.
func TestRateLimitedCarriesRetryAfter(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	h := newHarness(t, up.URL)

	_, body := h.post(t, `{"message":"hi"}`)
	var payload errorPayload
	if err := json.Unmarshal([]byte(findEvent(t, events(t, body), EventError)[1]), &payload); err != nil {
		t.Fatalf("error payload: %v", err)
	}
	if payload.Code != "provider_rate_limited" || payload.RetryAfterMS != 7000 {
		t.Fatalf("payload = %+v", payload)
	}
	if n := up.hits.Load(); n != 1 {
		t.Fatalf("upstream hits = %d, want 1", n)
	}
}

// TestUnreachableIsRetriedOnce: a 5xx is retried exactly once.
func TestUnreachableIsRetriedOnce(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	h := newHarness(t, up.URL)

	_, body := h.post(t, `{"message":"hi"}`)
	var payload errorPayload
	if err := json.Unmarshal([]byte(findEvent(t, events(t, body), EventError)[1]), &payload); err != nil {
		t.Fatalf("error payload: %v", err)
	}
	if payload.Code != "provider_unreachable" {
		t.Fatalf("code = %q", payload.Code)
	}
	if n := up.hits.Load(); n != 2 {
		t.Fatalf("upstream hits = %d, want 2 (one retry)", n)
	}
}

// TestNoProviderIsAConflict, not a stream: there is nothing to stream from.
func TestNoProviderIsAConflict(t *testing.T) {
	h := newHarness(t, "")
	status, body := h.post(t, `{"message":"hi"}`)
	if status != http.StatusConflict || !strings.Contains(body, "provider_not_configured") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

// TestEmptyMessageIsRejected.
func TestEmptyMessageIsRejected(t *testing.T) {
	up := newUpstream(t, streamOK)
	h := newHarness(t, up.URL)
	for _, body := range []string{`{}`, `{"message":"   "}`, `not json`} {
		status, _ := h.post(t, body)
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422", body, status)
		}
	}
	if up.hits.Load() != 0 {
		t.Fatal("an empty message reached the provider")
	}
}

// TestAuditRecordsTheSession is acceptance item 6: one ai.session event with
// model, tokens, tool_calls and approval_ids.
func TestAuditRecordsTheSession(t *testing.T) {
	up := newUpstream(t, streamOK)
	h := newHarness(t, up.URL)
	var sink bytes.Buffer
	rec := &recordingSink{buf: &sink}
	setSink(t, rec)

	_, _ = h.post(t, `{"message":"hi"}`)
	line := sink.String()
	if !strings.Contains(line, `"event":"ai.session"`) {
		t.Fatalf("missing ai.session: %s", line)
	}
	for _, want := range []string{`"model":"test-model"`, `"tokens":14`, `"tool_calls":0`, `"approval_ids":[]`, `"session_id":"sess_`} {
		if !strings.Contains(line, want) {
			t.Fatalf("audit line missing %s: %s", want, line)
		}
	}
	if strings.Contains(line, testKey) {
		t.Fatal("audit line leaks the key")
	}
}
