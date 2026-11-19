// Package client speaks the OpenAI-compatible chat API with streaming
// responses. It is deliberately small: one request shape, one response parser,
// and an error type that says what the caller should do (retry or not).
//
// The request context is passed straight to net/http, so a client that hangs up
// cancels the upstream call: the panel must not keep paying for an answer
// nobody is reading (01 §1.7).
package client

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

// Error codes. The SPA branches on these, so they are part of the API, not
// diagnostics.
const (
	CodeUnauthorized = "provider_unauthorized"
	CodeRateLimited  = "provider_rate_limited"
	CodeTimeout      = "provider_timeout"
	CodeUnreachable  = "provider_unreachable"
	CodeBadResponse  = "provider_bad_response"
)

// Error is a classified provider failure.
type Error struct {
	Code       string
	Msg        string
	RetryAfter time.Duration
	// Retryable is true for the two failures that are worth one more attempt
	// (timeout, unreachable). Auth and rate limits are not: repeating them
	// either fails again or makes the limit worse.
	Retryable bool
	// status is the upstream HTTP status, 0 for transport failures.
	status int
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

// Message is one turn of the conversation. ToolCalls and ToolCallID make the
// assistant/tool half of a function-calling exchange a real message rather than
// text that a strict provider would reject.
type Message struct {
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	ToolCalls  []MessageToolCall `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
}

// MessageToolCall is one call inside an assistant message.
type MessageToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// AssistantToolCalls converts assembled calls into an assistant message body.
func AssistantToolCalls(calls []ToolCall) []MessageToolCall {
	out := make([]MessageToolCall, 0, len(calls))
	for _, c := range calls {
		m := MessageToolCall{ID: c.ID, Type: "function"}
		m.Function.Name = c.Name
		m.Function.Arguments = string(c.Args)
		out = append(out, m)
	}
	return out
}

// Tool is a function the model may ask for, in OpenAI's tool shape.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ToolCall is one function call the model asked for.
type ToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Usage is what the provider reports at the end of a stream.
type Usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}

// Result is what a completed stream produced.
type Result struct {
	// Content is the whole answer, assembled from the deltas.
	Content      string
	FinishReason string
	Usage        Usage
	ToolCalls    []ToolCall
	// Deltas counts the text chunks handed to OnDelta, which is how the
	// handler knows whether a retry can still be invisible to the client.
	Deltas int
}

// Request is one chat completion.
type Request struct {
	BaseURL  string
	Model    string
	APIKey   string
	Messages []Message
	Tools    []Tool
}

// Callbacks receives the stream as it arrives. Both are optional.
type Callbacks struct {
	OnDelta func(text string)
}

// Client is reusable and safe for concurrent use.
type Client struct {
	HTTP *http.Client
}

// New returns a client with a 60s per-attempt timeout: one HTTP exchange, not
// the whole turn (the turn is bounded at 90s by the caller).
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 60 * time.Second}}
}

type completionRequest struct {
	Model         string          `json:"model"`
	Messages      []Message       `json:"messages"`
	Stream        bool            `json:"stream"`
	StreamOptions map[string]bool `json:"stream_options,omitempty"`
	Tools         []toolSpec      `json:"tools,omitempty"`
}

type toolSpec struct {
	Type     string       `json:"type"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Stream runs one chat completion and reports text deltas through cb.
//
// A non-nil error always means nothing usable arrived: either the request never
// opened or it broke mid-stream. The caller decides about retrying using
// Error.Retryable and Result.Deltas.
func (c *Client) Stream(ctx context.Context, req Request, cb Callbacks) (Result, error) {
	if strings.TrimSpace(req.BaseURL) == "" {
		return Result{}, &Error{Code: CodeUnreachable, Msg: "no base_url configured"}
	}
	body, err := json.Marshal(buildBody(req))
	if err != nil {
		return Result{}, &Error{Code: CodeBadResponse, Msg: err.Error()}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(req.BaseURL), strings.NewReader(string(body)))
	if err != nil {
		return Result{}, &Error{Code: CodeUnreachable, Msg: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if req.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
	}

	resp, err := c.http().Do(httpReq)
	if err != nil {
		return Result{}, classifyTransport(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Result{}, classifyStatus(resp)
	}
	return parseStream(resp.Body, cb)
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func buildBody(req Request) completionRequest {
	body := completionRequest{
		Model:    req.Model,
		Messages: req.Messages,
		Stream:   true,
		// Ask for the usage block: without it a streamed answer reports no
		// token counts and the audit line has nothing to record.
		StreamOptions: map[string]bool{"include_usage": true},
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, toolSpec{Type: "function",
			Function: toolFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters}})
	}
	return body
}

func endpoint(base string) string {
	return strings.TrimRight(base, "/") + "/chat/completions"
}

// parseStream reads SSE frames until [DONE] or EOF.
func parseStream(r io.Reader, cb Callbacks) (Result, error) {
	var out Result
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	// tool calls arrive in fragments keyed by index; they are emitted once the
	// stream ends, because a partial argument list is not callable.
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
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return out, &Error{Code: CodeBadResponse, Msg: "stream frame is not JSON: " + err.Error()}
		}
		applyChunk(&out, chunk, calls, cb)
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return out, err
		}
		return out, classifyTransport(context.Background(), err)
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

// classifyStatus maps an HTTP failure to a code and says whether to retry.
func classifyStatus(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Code: CodeUnauthorized, Msg: msg, status: resp.StatusCode}
	case http.StatusTooManyRequests:
		return &Error{Code: CodeRateLimited, Msg: msg, RetryAfter: retryAfter(resp), status: resp.StatusCode}
	}
	if resp.StatusCode >= 500 {
		return &Error{Code: CodeUnreachable, Msg: msg, Retryable: true, status: resp.StatusCode}
	}
	return &Error{Code: CodeBadResponse, Msg: msg, status: resp.StatusCode}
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

// classifyTransport separates "took too long" from "could not reach".
func classifyTransport(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Code: CodeTimeout, Msg: "upstream did not answer in time", Retryable: true}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Code: CodeTimeout, Msg: err.Error(), Retryable: true}
	}
	return &Error{Code: CodeUnreachable, Msg: err.Error(), Retryable: true}
}

// StatusOf returns the upstream status of an Error, or 0.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}

// String keeps error messages out of logs when the message may echo the
// request body: providers sometimes quote the Authorization header back.
func (e *Error) String() string { return fmt.Sprintf("%s (status %d)", e.Code, e.status) }
