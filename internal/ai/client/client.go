// Package client speaks the OpenAI-compatible chat API with streaming
// responses. It is deliberately small: one request shape, one response parser,
// and an error type that says what the caller should do (retry or not).
//
// The request context is passed straight to net/http, so a client that hangs up
// cancels the upstream call: the panel must not keep paying for an answer
// nobody is reading (01 §1.7).
package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
	Role    string `json:"role"`
	Content string `json:"content"`
	// ReasoningContent is the assistant's thinking for this message. DeepSeek
	// requires it back on the next request when the message also carries tool
	// calls; providers that do not know the field ignore it.
	ReasoningContent string            `json:"reasoning_content,omitempty"`
	ToolCalls        []MessageToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string            `json:"tool_call_id,omitempty"`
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
// WireName is the provider-safe spelling sent in the tools catalogue; Name stays
// the panel's dotted identity for policy and execution.
func AssistantToolCalls(calls []ToolCall) []MessageToolCall {
	out := make([]MessageToolCall, 0, len(calls))
	for _, c := range calls {
		m := MessageToolCall{ID: c.ID, Type: "function"}
		m.Function.Name = c.Name
		if c.WireName != "" {
			m.Function.Name = c.WireName
		}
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
// WireName is only for assistant history: providers that enforce the OpenAI
// function-name grammar cannot accept the panel's dotted names.
type ToolCall struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Args     json.RawMessage `json:"args"`
	WireName string          `json:"-"`
}

// Usage is what the provider reports at the end of a stream.
type Usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}

// Result is what a completed stream produced.
type Result struct {
	Content string
	// Reasoning is the accumulated thinking stream, already forwarded through
	// Callbacks.OnReasoning. It is kept here for the assistant history echo.
	Reasoning    string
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
	// Optional model controls. Empty / zero means "leave it to the provider".
	Thinking        string
	ReasoningEffort string
	MaxTokens       int64
}

// Callbacks receives the stream as it arrives. Both are optional.
type Callbacks struct {
	OnDelta func(text string)
	// OnReasoning receives thinking deltas (reasoning_content, or reasoning on
	// gateways that spell it that way). It is optional; a nil callback still
	// accumulates Result.Reasoning.
	OnReasoning func(text string)
}

// Client is reusable and safe for concurrent use.
type Client struct {
	HTTP *http.Client
}

// New returns a client with a 5m per-attempt timeout: one HTTP exchange, not
// the whole turn (the turn is bounded at 15 minutes by the caller). Thinking
// models can spend minutes on a long tool result before the first token.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 5 * time.Minute}}
}

type completionRequest struct {
	Model           string          `json:"model"`
	Messages        []Message       `json:"messages"`
	Stream          bool            `json:"stream"`
	StreamOptions   map[string]bool `json:"stream_options,omitempty"`
	Tools           []toolSpec      `json:"tools,omitempty"`
	Thinking        *thinkingSpec   `json:"thinking,omitempty"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	MaxTokens       int64           `json:"max_tokens,omitempty"`
}

// thinkingSpec is the OpenAI-compatible spelling DeepSeek uses for the
// on/off switch: {"thinking":{"type":"enabled"}}. Auto omits it so the model's
// own default wins.
type thinkingSpec struct {
	Type string `json:"type"`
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

// toolCallDelta is one streamed fragment of a tool call. Index is a pointer
// because "index absent" and "index 0" are different: several OpenAI-compatible
// gateways omit the field, and decoding a missing one as 0 merged every call of
// the turn into the first (see client_parse.go's assembler).
type toolCallDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string          `json:"content"`
			ReasoningContent string          `json:"reasoning_content"`
			Reasoning        string          `json:"reasoning"`
			ToolCalls        []toolCallDelta `json:"tool_calls"`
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
	switch strings.ToLower(strings.TrimSpace(req.Thinking)) {
	case "on":
		body.Thinking = &thinkingSpec{Type: "enabled"}
	case "off":
		body.Thinking = &thinkingSpec{Type: "disabled"}
	}
	body.ReasoningEffort = strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if body.Thinking != nil && body.Thinking.Type == "disabled" {
		body.ReasoningEffort = ""
	}
	body.MaxTokens = req.MaxTokens
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, toolSpec{Type: "function",
			Function: toolFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters}})
	}
	return body
}

func endpoint(base string) string {
	return strings.TrimRight(base, "/") + "/chat/completions"
}

// StatusOf returns the upstream status of an Error, or 0.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}
