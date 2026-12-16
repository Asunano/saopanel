package client

// Stream parsing and the few error classifiers that keep upstream text out of
// the panel's logs. Split from client.go so each file stays inside the
// structural budget without changing the public API.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// maxStreamBytes bounds the assistant text one turn may accumulate on the
// server. Deltas are forwarded to the browser as they arrive, but the panel
// keeps a full copy for the history echo, and the panel shares its process with
// every module: an upstream that streams without end must be cut off rather
// than allowed to grow the heap until the panel dies.
const maxStreamBytes = 8 << 20 // 8 MiB of content + reasoning + tool payload per turn

// parseStream reads SSE frames until [DONE] or EOF. An HTTP 200 with no JSON
// data frame is a bad response: a JSON body or an HTML error page must not
// become an empty successful answer.
func parseStream(r io.Reader, cb Callbacks) (Result, error) {
	var out Result
	frames := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	calls := newToolCallSlots()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "[DONE]" {
			frames++
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return out, &Error{Code: CodeBadResponse, Msg: "stream frame is not JSON: " + redact(err.Error())}
		}
		frames++
		if err := applyChunk(&out, chunk, calls, cb); err != nil {
			return out, err
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return out, err
		}
		return out, classifyTransport(context.Background(), err)
	}
	if frames == 0 {
		return out, &Error{Code: CodeBadResponse,
			Msg: "upstream returned HTTP 200 without an SSE data frame"}
	}
	out.ToolCalls = collectCalls(calls.calls)
	return out, nil
}

func applyChunk(out *Result, chunk streamChunk, calls *toolCallSlots, cb Callbacks) error {
	if chunk.Usage != nil {
		out.Usage = Usage{Prompt: chunk.Usage.PromptTokens,
			Completion: chunk.Usage.CompletionTokens, Total: chunk.Usage.TotalTokens}
	}
	for _, choice := range chunk.Choices {
		// Thinking first: a provider may send both in one frame, and the UI
		// renders the reasoning block above the answer.
		reasoning := choice.Delta.ReasoningContent
		if reasoning == "" {
			reasoning = choice.Delta.Reasoning
		}
		if reasoning != "" {
			if err := checkStreamBudget(out, reasoning); err != nil {
				return err
			}
			out.Reasoning += reasoning
			// Reasoning is visible to the client too, so a retry after it
			// cannot pretend to be invisible.
			out.Deltas++
			if cb.OnReasoning != nil {
				cb.OnReasoning(reasoning)
			}
		}
		if text := choice.Delta.Content; text != "" {
			if err := checkStreamBudget(out, text); err != nil {
				return err
			}
			out.Content += text
			out.Deltas++
			if cb.OnDelta != nil {
				cb.OnDelta(text)
			}
		}
		for _, tc := range choice.Delta.ToolCalls {
			if err := calls.apply(tc, len(out.Content)+len(out.Reasoning)); err != nil {
				return err
			}
		}
		if choice.FinishReason != "" {
			out.FinishReason = choice.FinishReason
		}
	}
	return nil
}

// checkStreamBudget refuses the next piece of text when the turn is already at
// the panel limit. It runs before the append, so the accumulated copy never
// exceeds maxStreamBytes.
func checkStreamBudget(out *Result, more string) error {
	if len(out.Content)+len(out.Reasoning)+len(more) > maxStreamBytes {
		return &Error{Code: CodeBadResponse, Msg: "upstream response exceeds the panel limit"}
	}
	return nil
}

// checkToolBudget refuses a tool call fragment that would push the turn past
// the panel limit. The arguments of a tool call are kept until the call runs,
// so they share the budget with the text: an upstream that streams arguments
// forever must be cut off like one that streams prose forever (F-05).
func checkToolBudget(used, payload, more int) error {
	if used+payload+more > maxStreamBytes {
		return &Error{Code: CodeBadResponse, Msg: "upstream response exceeds the panel limit"}
	}
	return nil
}

// toolCallSlots assembles streamed tool_call fragments into whole calls.
//
// The OpenAI wire format keys every fragment by `index`, but gateways differ in
// ways the panel has to survive: some omit the field entirely, some reuse one
// index for two calls, and some resend the whole function name on every frame.
// The assembler keeps one call per call: a fragment that starts a new call gets
// a fresh slot instead of being folded into the previous one.
type toolCallSlots struct {
	calls map[int]*ToolCall
	// last is the slot the previous fragment belonged to, -1 before the first.
	// A fragment without an index continues it: arguments arrive in pieces.
	last int
	// bytes counts the payload of every call so far: the names and the
	// arguments. They are kept until the call runs, so they count against the
	// panel's stream budget (F-05).
	bytes int
}

func newToolCallSlots() *toolCallSlots {
	return &toolCallSlots{calls: map[int]*ToolCall{}, last: -1}
}

// apply folds one fragment into the call it belongs to. It refuses a fragment
// that would take the turn past the panel limit.
func (s *toolCallSlots) apply(tc toolCallDelta, used int) error {
	slot := s.slotFor(tc)
	cur := s.calls[slot]
	if tc.ID != "" {
		cur.ID = tc.ID
	}
	name := appendName(cur.Name, tc.Function.Name)
	grown := len(name) - len(cur.Name)
	if err := checkToolBudget(used, s.bytes, grown+len(tc.Function.Arguments)); err != nil {
		return err
	}
	s.bytes += grown + len(tc.Function.Arguments)
	cur.Name = name
	cur.Args = append(cur.Args, tc.Function.Arguments...)
	s.last = slot
	return nil
}

// slotFor finds the slot a fragment continues, opening a new one when the
// fragment starts a call.
func (s *toolCallSlots) slotFor(tc toolCallDelta) int {
	switch {
	case tc.Index != nil:
		slot := *tc.Index
		cur := s.calls[slot]
		// One index, two ids: the gateway reused the slot for a second call.
		// Merging them is what turned "read_file"+"list_dir" into one name
		// that no tool answers to.
		if cur != nil && tc.ID != "" && cur.ID != "" && cur.ID != tc.ID {
			return s.open()
		}
		if cur == nil {
			s.calls[slot] = &ToolCall{}
		}
		return slot
	case tc.ID != "":
		// No index but a known id: the fragment continues that call.
		if slot, ok := s.byID(tc.ID); ok {
			return slot
		}
		return s.open()
	default:
		// No index and no id: continuation of the previous fragment, unless
		// this is the first one.
		if s.last >= 0 {
			return s.last
		}
		return s.open()
	}
}

// open allocates a slot above every index in use, so collectCalls keeps the
// order in which the calls started.
func (s *toolCallSlots) open() int {
	slot := 0
	for i := range s.calls {
		if i >= slot {
			slot = i + 1
		}
	}
	s.calls[slot] = &ToolCall{}
	return slot
}

func (s *toolCallSlots) byID(id string) (int, bool) {
	for slot, c := range s.calls {
		if c.ID == id {
			return slot, true
		}
	}
	return 0, false
}

// appendName joins a name fragment without doubling a name that the upstream
// sends in full on every frame: "read_file"+"read_file" is one name, while
// "read_"+"file" is also one name.
func appendName(have, fragment string) string {
	switch {
	case fragment == "":
		return have
	case have == "":
		return fragment
	case strings.HasPrefix(fragment, have):
		// The frame repeats (or completes) what we already have.
		return fragment
	default:
		return have + fragment
	}
}

// collectCalls returns the assembled calls in index order. Iterating 0..len-1
// used to drop every call whose index was not part of a dense range: one lost
// frame upstream silently removed a tool call the model did ask for.
func collectCalls(calls map[int]*ToolCall) []ToolCall {
	if len(calls) == 0 {
		return nil
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	out := make([]ToolCall, 0, len(idx))
	for _, i := range idx {
		out = append(out, *calls[i])
	}
	return out
}

// classifyStatus maps an HTTP failure to a code and says whether to retry. The
// upstream body is deliberately not copied into Msg: gateways like to quote the
// Authorization header, and that body ends up in the operator's log.
func classifyStatus(resp *http.Response) error {
	phrase := fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode)
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Code: CodeUnauthorized, Msg: phrase + "; check the API key", status: resp.StatusCode}
	case http.StatusTooManyRequests:
		return &Error{Code: CodeRateLimited, Msg: phrase + "; wait before retrying",
			RetryAfter: retryAfter(resp), status: resp.StatusCode}
	}
	if resp.StatusCode >= 500 {
		return &Error{Code: CodeUnreachable, Msg: phrase, Retryable: true, status: resp.StatusCode}
	}
	return &Error{Code: CodeBadResponse, Msg: phrase + "; the endpoint or model may be wrong", status: resp.StatusCode}
}

func retryAfter(resp *http.Response) time.Duration {
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

// classifyTransport separates "took too long" from "could not reach". The
// message is redacted because net/http errors can quote the request URL.
func classifyTransport(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Code: CodeTimeout, Msg: "upstream did not answer in time", Retryable: true}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Code: CodeTimeout, Msg: "upstream did not answer in time: " + redact(err.Error()), Retryable: true}
	}
	return &Error{Code: CodeUnreachable, Msg: "could not reach the endpoint: " + redact(err.Error()), Retryable: true}
}

// redact removes sk-* tokens in one left-to-right pass. It never re-scans the
// marker it just wrote, so "sk-" or "sk-***" cannot grow forever.
func redact(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		found := strings.Index(s[i:], "sk-")
		if found < 0 {
			b.WriteString(s[i:])
			break
		}
		found += i
		b.WriteString(s[i:found])
		if strings.HasPrefix(s[found:], "sk-***") {
			b.WriteString("sk-***")
			i = found + len("sk-***")
			continue
		}
		end := found + 3
		for end < len(s) && tokenChar(s[end]) {
			end++
		}
		b.WriteString("sk-***")
		i = end
	}
	return b.String()
}

func tokenChar(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
