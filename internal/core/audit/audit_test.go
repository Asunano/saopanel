package audit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"log/slog"
)

// lockedBuffer is a bytes.Buffer that tolerates the concurrent writes the
// acceptance item asks for (100 goroutines, no loss).
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines(t *testing.T) []string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b.buf.Bytes()))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			out = append(out, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}
	return out
}

func newSink(buf *lockedBuffer) *LogSink {
	return NewLogSink(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
}

// TestEventCarriesEveryField is the contract with a future SQLite sink: the
// fixed fields are all there, named as documented.
func TestEventCarriesEveryField(t *testing.T) {
	buf := &lockedBuffer{}
	sink := newSink(buf)
	sink.Emit(context.Background(), Event{
		TS:         time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC),
		Actor:      "admin",
		Event:      "ai.session",
		Module:     "ai",
		Tool:       "file.write",
		Path:       "/var/www/demo/index.html",
		SHA256:     "57c9690b",
		ApprovalID: "ap_1",
		SessionID:  "sess_1",
		Model:      "gpt-4o-mini",
		Tokens:     1234,
	})

	lines := buf.lines(t)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1", len(lines))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("line is not JSON: %v (%s)", err, lines[0])
	}
	want := map[string]any{
		"audit_event": "ai.session",
		"actor":       "admin",
		"module":      "ai",
		"tool":        "file.write",
		"path":        "/var/www/demo/index.html",
		"sha256":      "57c9690b",
		"approval_id": "ap_1",
		"session_id":  "sess_1",
		"model":       "gpt-4o-mini",
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v, want %v (line: %s)", k, got[k], v, lines[0])
		}
	}
	// tokens is a number in JSON, not a string.
	if n, ok := got["tokens"].(float64); !ok || int(n) != 1234 {
		t.Fatalf("tokens = %v (%T)", got["tokens"], got["tokens"])
	}
	if _, ok := got["audit_ts"]; !ok {
		t.Fatal("audit_ts missing: an event without a time cannot be ordered")
	}
}

// TestApprovalJTIIsAChainFieldNotAJournalField pins the split between the two
// representations of one event: the JSON spelling carries approval_jti for a
// sink that owns a column, while the journal line never names the spent token —
// the jti is a pointer into approval_consumed, and a log line is copied, tailed
// and shipped. request_id stays in the line, because joining a line to a panel
// trace is what it is for.
func TestApprovalJTIIsAChainFieldNotAJournalField(t *testing.T) {
	ev := Event{Event: "api.write", RequestID: "req_1", ApprovalJTI: "jti_abc123"}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if !strings.Contains(string(raw), `"approval_jti":"jti_abc123"`) ||
		!strings.Contains(string(raw), `"request_id":"req_1"`) {
		t.Fatalf("the chain spelling lost a column: %s", raw)
	}

	buf := &lockedBuffer{}
	newSink(buf).Emit(context.Background(), ev)
	line := buf.lines(t)[0]
	if strings.Contains(line, "jti_abc123") || strings.Contains(line, "approval_jti") {
		t.Fatalf("approval jti reached the journal: %s", line)
	}
	if !strings.Contains(line, `"request_id":"req_1"`) {
		t.Fatalf("request_id missing from the journal line: %s", line)
	}
}

// TestSecretNeverReachesTheTrail is the acceptance grep in unit form: no
// plaintext key, one redaction marker.
func TestSecretNeverReachesTheTrail(t *testing.T) {
	buf := &lockedBuffer{}
	newSink(buf).Emit(context.Background(), Event{
		Event: "ai.provider_saved",
		Extra: map[string]any{
			"api_key":     "sk-live-1234567890",
			"master_key":  "deadbeef",
			"key_cipher":  "base64blob",
			"provider_id": "ai_1",
		},
	})
	line := buf.lines(t)[0]
	for _, secret := range []string{"sk-live-1234567890", "deadbeef", "base64blob"} {
		if strings.Contains(line, secret) {
			t.Fatalf("%q reached the trail: %s", secret, line)
		}
	}
	if !strings.Contains(line, "***") {
		t.Fatalf("redaction marker missing: %s", line)
	}
	if !strings.Contains(line, "ai_1") {
		t.Fatalf("non-secret extra was dropped: %s", line)
	}
}

// TestTokensAreNotRedacted: "tokens" is usage, "token" is a credential. The
// suffix rule must not eat the count.
func TestTokensAreNotRedacted(t *testing.T) {
	got := Redact(map[string]any{"tokens": 42, "token": "abc", "input_tokens": 7})
	if got["tokens"] != 42 || got["input_tokens"] != 7 {
		t.Fatalf("token counts were redacted: %v", got)
	}
	if got["token"] != "***" {
		t.Fatalf("credential survived: %v", got)
	}
}

// TestConcurrentEmitLosesNothing is the 100-goroutine acceptance item: one line
// per event, all parseable.
func TestConcurrentEmitLosesNothing(t *testing.T) {
	const goroutines, each = 100, 10
	buf := &lockedBuffer{}
	sink := newSink(buf)

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(i int) {
			defer wg.Done()
			for j := 0; j < each; j++ {
				sink.Emit(context.Background(), Event{
					Event: "test.concurrent",
					Extra: map[string]any{"goroutine": i, "seq": j},
				})
			}
		}(i)
	}
	wg.Wait()

	lines := buf.lines(t)
	if len(lines) != goroutines*each {
		t.Fatalf("got %d lines, want %d", len(lines), goroutines*each)
	}
	for _, line := range lines {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("interleaved write: %v (%s)", err, line)
		}
	}
}

// TestSetSinkRoutesEmit: the process-wide sink is the single switch M2 flips.
func TestSetSinkRoutesEmit(t *testing.T) {
	buf := &lockedBuffer{}
	SetSink(newSink(buf))
	defer SetSink(nil)

	Emit(context.Background(), Event{Event: "test.route"})
	if lines := buf.lines(t); len(lines) != 1 || !strings.Contains(lines[0], "test.route") {
		t.Fatalf("Emit did not reach the sink: %v", lines)
	}
	// nil means back to the default sink, never a nil dereference.
	SetSink(nil)
	Emit(context.Background(), Event{Event: "test.after_reset"})
}
