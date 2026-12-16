// Package agentlink is the panel's narrow door to one node's HTTP API for the
// AI surface (P9-6).
//
// It is deliberately smaller than the BFF handler layer: the AI module and the
// executable-skill tools need "call this path on this node with this approval",
// and nothing about HTTP routing, browser headers or response mapping. The
// composition root implements Link over the one bff.Client, so every AI write
// still spends a panel-signed approval token and every read still uses the same
// credential as the browser.
package agentlink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// Failure is one agent refusal or transport fault with a stable code. The panel
// maps it to a browser error; the AI returns it to the model as tool output.
type Failure struct {
	// Status is the HTTP status the node answered, or 502/503 for a panel-side
	// transport problem.
	Status int
	Code   string
	Msg    string
}

func (f *Failure) Error() string {
	if f.Code == "" {
		return f.Msg
	}
	return f.Code + ": " + f.Msg
}

// ErrUnavailable means no link is wired: a panel built without the node hub
// answers 503 instead of pretending the node is offline.
var ErrUnavailable = errors.New("agent link unavailable")

// Approval is the agent approval one call spends. The tool id and risk class
// must match the agent's route table; the link signs the exact request bytes.
type Approval struct {
	Tool  string
	Risk  string
	Actor string
}

// Request is one agent API call.
type Request struct {
	Method string
	// Path is the agent path starting with /v1/.
	Path string
	// Query is forwarded byte-for-byte without a leading '?'.
	Query string
	// Header carries only the entries the caller means to send.
	Header http.Header
	// Body is streamed when set; BodyBytes wins when both are set, because an
	// approval hash is computed over these exact bytes.
	Body      io.Reader
	BodyBytes []byte
	// Approval, when non-nil, is minted by the link and sent as
	// X-Approval-Token.
	Approval *Approval
	// Timeout bounds this call; zero keeps the client default.
	Timeout time.Duration
}

// Response is the agent's answer. Body is bounded by the client's limit, not by
// the caller: an attachment chunk answer is a small JSON envelope.
type Response struct {
	Status      int
	Header      http.Header
	Body        []byte
	ETag        string
	RetryAfter  string
	ContentType string
}

// Link sends calls to a node by id.
type Link interface {
	Do(ctx context.Context, nodeID string, req Request) (Response, error)
}
