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
	"strconv"
	"strings"
	"time"
)

// parseStream reads SSE frames until [DONE] or EOF. An HTTP 200 with no JSON
// data frame is a bad response: a JSON body or an HTML error page must not
// become an empty successful answer.
func parseStream(r io.Reader, cb Callbacks) (Result, error) {
	var out Result
	frames := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	calls := map[int]*ToolCall{}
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
		applyChunk(&out, chunk, calls, cb)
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
	out.ToolCalls = collectCalls(calls)
	return out, nil
}

func applyChunk(out *Result, chunk streamChunk, calls map[int]*ToolCall, cb Callbacks) {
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
			out.Reasoning += reasoning
			// Reasoning is visible to the client too, so a retry after it
			// cannot pretend to be invisible.
			out.Deltas++
			if cb.OnReasoning != nil {
				cb.OnReasoning(reasoning)
			}
		}
		if text := choice.Delta.Content; text != "" {
			out.Content += text
			out.Deltas++
			if cb.OnDelta != nil {
				cb.OnDelta(text)
			}
		}
		for _, tc := range choice.Delta.ToolCalls {
			cur := calls[tc.Index]
			if cur == nil {
				cur = &ToolCall{}
				calls[tc.Index] = cur
			}
			if tc.ID != "" {
				cur.ID = tc.ID
			}
			cur.Name += tc.Function.Name
			cur.Args = append(cur.Args, tc.Function.Arguments...)
		}
		if choice.FinishReason != "" {
			out.FinishReason = choice.FinishReason
		}
	}
}

func collectCalls(calls map[int]*ToolCall) []ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]ToolCall, 0, len(calls))
	for i := 0; i < len(calls); i++ {
		if c, ok := calls[i]; ok {
			out = append(out, *c)
		}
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
