// Package audit owns the audit trail.
//
// Every security-relevant thing that happens becomes an Event with fixed
// fields, and a Sink decides where events go (08 §6 ⑥). Today the only sink is
// a structured log line; the hash-chained SQLite table (01 §6) lands in M2
// behind the same interface, so call sites never change again.
//
// Two rules hold for every sink:
//   - an event is data, not a message: the field names are the contract, so a
//     consumer can filter on event= without parsing prose;
//   - a secret never reaches the trail: keys and passwords are redacted here,
//     once, instead of being remembered at each call site.
package audit

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Event is one auditable fact. Field names are the stable contract; the JSON
// spelling is what a Sink serialises.
//
// Empty fields are omitted rather than written as "" so a trail entry says only
// what happened: a read event has no sha256, an AI event has a model.
type Event struct {
	TS         time.Time `json:"ts"`
	Actor      string    `json:"actor,omitempty"`
	Event      string    `json:"event"`
	Module     string    `json:"module,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Path       string    `json:"path,omitempty"`
	SHA256     string    `json:"sha256,omitempty"`
	ApprovalID string    `json:"approval_id,omitempty"`
	// ApprovalJTI is the jti of the approval token a write consumed. It is the
	// only link from a row back to the local approval_consumed record: one
	// approval may be retried with a new jti, so approval_id alone cannot say
	// which token was spent. Empty means no approval was needed.
	ApprovalJTI string `json:"approval_jti,omitempty"`
	// RequestID joins a row to the request that produced it, which is how a
	// panel trace and one node chain row are matched without guessing by
	// timestamp. The sinks that own the columns (NodeSink) store it as a field,
	// so Extra must not repeat it.
	RequestID string `json:"request_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Model     string `json:"model,omitempty"`
	Tokens    int    `json:"tokens,omitempty"`
	// Extra carries the event-specific leftovers (path_before, bytes, cause…).
	// Secret-looking keys are redacted before they are written.
	Extra map[string]any `json:"extra,omitempty"`
}

// Sink receives events. Implementations must be safe for concurrent use: the
// panel emits from request handlers, the job runner and background sweepers at
// the same time.
type Sink interface {
	Emit(ctx context.Context, ev Event)
}

// MultiSink fans one event out to several sinks. It is how the panel keeps the
// structured journal line while also writing the hash-chained SQLite table:
// call sites still see one Emit.
type MultiSink struct {
	Sinks []Sink
}

// Emit sends to every non-nil sink in order.
func (m MultiSink) Emit(ctx context.Context, ev Event) {
	for _, s := range m.Sinks {
		if s != nil {
			s.Emit(ctx, ev)
		}
	}
}

// LogSink writes one structured line per event: `msg=audit` plus the event's
// fields as attributes. With a JSON log handler the line is a JSON object; with
// the default text handler it is key=value, which journalctl filters happily.
type LogSink struct {
	log *slog.Logger
}

// NewLogSink wraps a logger. A nil logger means slog.Default().
func NewLogSink(log *slog.Logger) *LogSink {
	if log == nil {
		log = slog.Default()
	}
	return &LogSink{log: log}
}

// Emit writes the event. TS is filled in when the caller left it zero, so a
// sink never has to trust the producer for ordering.
func (s *LogSink) Emit(ctx context.Context, ev Event) {
	if ev.TS.IsZero() {
		ev.TS = time.Now().UTC()
	}
	args := make([]any, 0, 4+2*len(ev.Extra))
	args = append(args, "audit_ts", ev.TS.Format(time.RFC3339Nano))
	for _, f := range ev.fields() {
		if f.value != "" && f.value != 0 {
			args = append(args, f.name, f.value)
		}
	}
	for k, v := range Redact(ev.Extra) {
		args = append(args, k, v)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.log.Log(ctx, slog.LevelInfo, "audit", args...)
}

// field is one non-Extra attribute, kept in declaration order so the line reads
// like the struct.
type field struct {
	name  string
	value any
}

func (e Event) fields() []field {
	return []field{
		{"actor", e.Actor},
		// audit_event, not event: every grep written against M1-A evidence
		// keeps working, and the log key stays distinguishable from a stray
		// "event" attribute a caller might add.
		{"audit_event", e.Event},
		{"module", e.Module},
		{"tool", e.Tool},
		{"path", e.Path},
		{"sha256", e.SHA256},
		{"approval_id", e.ApprovalID},
		// request_id is a journal attribute like any other. approval_jti is
		// deliberately absent: it is the token pointer of the chain row and has
		// no business in a log line a grep, an operator or a log shipper reads.
		{"request_id", e.RequestID},
		{"session_id", e.SessionID},
		{"model", e.Model},
		{"tokens", e.Tokens},
	}
}

// secretNames are the Extra keys whose value never goes to the trail. The list
// is explicit rather than "contains key", which would also eat token counts.
var secretNames = map[string]bool{
	"key": true, "api_key": true, "apikey": true, "key_cipher": true,
	"secret": true, "password": true, "passwd": true, "credential": true,
	"credentials": true, "token": true, "nonce": true, "master_key": true,
}

// Redact replaces every secret-looking Extra value with "***". It returns a new
// map: the caller's event is not modified.
func Redact(extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return nil
	}
	out := make(map[string]any, len(extra))
	for k, v := range extra {
		if isSecretName(k) {
			out[k] = "***"
			continue
		}
		out[k] = v
	}
	return out
}

func isSecretName(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	if secretNames[k] {
		return true
	}
	for _, suffix := range []string{"_key", "_secret", "_password", "_token", "_cipher"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

var (
	mu   sync.RWMutex
	sink Sink = NewLogSink(nil)
)

// SetSink replaces the process-wide sink. It exists for tests and for M2's
// SQLite sink; the panel calls it once at startup.
func SetSink(s Sink) {
	mu.Lock()
	defer mu.Unlock()
	if s == nil {
		s = NewLogSink(nil)
	}
	sink = s
}

// Emit sends one event to the process-wide sink.
//
// Redaction happens here, at the single door every producer goes through, not
// inside one sink: a future SQLite sink, a test recorder and the log sink must
// all receive the same redacted event, or the trail has a hole that depends on
// which sink is installed.
func Emit(ctx context.Context, ev Event) {
	ev.Extra = Redact(ev.Extra)
	mu.RLock()
	s := sink
	mu.RUnlock()
	s.Emit(ctx, ev)
}
