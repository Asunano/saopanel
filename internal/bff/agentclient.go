// Package bff is the outbound half of the panel's role as a BFF: it calls a
// node agent's loopback HTTP API on behalf of an already-authenticated panel
// request. It owns no policy: authentication, RBAC, 2FA and CSRF stay in
// internal/api.
//
// Two credentials cross this package: the per-node static local-admin token
// (docs/design/agent-api.md §3.4), read from a 0600 file, and — for a write — an
// approval token signed with the panel key (approval.go, §4). A read-only panel
// swaps the static token for a short-lived client JWT carrying read scopes only
// (§3.1-3.3, SetReadOnly); it never reads the token file. The target always
// comes from the node registry, never from the request, and must be loopback
// HTTP: a remote agent is reached through its tunnel.
//
// Client delegates the wire call to a Transport (transport.go). LoopbackTransport
// is the single-host data plane today; replacing it changes no caller here or
// in internal/api.
package bff

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

var (
	// ErrAgentAPIUnavailable means the panel could not even ask: a bad address,
	// a missing/insecure token file, or a refused connection. Mapped to 503.
	ErrAgentAPIUnavailable = errors.New("agent api unavailable")
	// ErrUpstreamTimeout is a request that started but did not finish inside
	// the BFF budget.
	ErrUpstreamTimeout = errors.New("agent api request timed out")
	// ErrResponseTooLarge is a body above MaxResponseBytes: an upstream contract
	// violation, not a transient transport failure.
	ErrResponseTooLarge = errors.New("agent api response exceeds the size limit")
	// ErrRequestInvalid is a ProxyRequest outside the proxy contract: a panel bug.
	ErrRequestInvalid = errors.New("bff request is invalid")
	// ErrReadOnly means a read-only panel tried to do something its client JWT
	// cannot authorise: a non-read method, or a read without a signer key.
	ErrReadOnly = errors.New("read-only panel client")
)

const (
	// DefaultTimeout is §2.6's synchronous request budget minus panel work. It
	// is only the default: a ProxyRequest.Timeout overrides it per call, and
	// the caller's context deadline can shorten either.
	DefaultTimeout = 5 * time.Second
	// MaxResponseBytes is §2.6's JSON response bound (4 MiB).
	MaxResponseBytes = 4 << 20
)

// Response is the parts of an agent response the BFF forwards. Headers are
// copied explicitly so an agent can never add a Set-Cookie or a redirect.
type Response struct {
	Status      int
	Body        []byte
	ETag        string
	ContentType string
	// RetryAfter is kept so a throttled agent can tell the browser when to
	// retry (§14.3: preserve ETag, Retry-After, Content-Range).
	RetryAfter string
}

// Client calls one or more node agents. It is safe for concurrent use.
type Client struct {
	// creds is the panel-side credential state a call needs. It is shared by
	// pointer with the installed transport, so SetSigner and SetReadOnly reach
	// whichever transport performs the call.
	creds *credentials
	// transport performs the wire call. One Client serves every node, so the
	// node id and the registry address travel with each call.
	transport Transport
	// log is reused when UseTunnel installs the tunnel transport later, so both
	// data planes log through the one logger New received.
	log *slog.Logger
	// mtls is the installed panel client identity; nil when no mTLS material is
	// configured. ReloadMTLS reaches it.
	mtls *MTLSTransport
}

// New builds a client whose calls go over loopback HTTP, the only data plane
// there is today. An empty tokenFile is accepted here and reported as
// ErrAgentAPIUnavailable by the first request, which keeps startup independent
// of whether the agent has already created the file.
func New(tokenFile string, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	c := &Client{creds: newCredentials(tokenFile), log: logger}
	c.installTransport(newLoopbackTransport(c.creds, logger))
	return c
}

// installTransport makes t the call path for every Do and Stream. New installs
// the loopback transport; this is where a tunnel transport is installed later
// (P8-3), from inside this package, since it must share the credential state.
func (c *Client) installTransport(t Transport) { c.transport = t }

// SetReadOnly makes every call authenticate with a signed client JWT instead
// of the static local-admin token (P5b read-only panel). clientID is the
// panel_client_keys.client_id the agent's trust copy knows; scopes are the
// read scopes it may carry. The static token file is never read in this mode.
// An empty clientID fails closed: reads answer ErrReadOnly.
func (c *Client) SetReadOnly(clientID string, scopes []string) {
	c.creds.setReadOnly(clientID, scopes)
}

// ProxyRequest is one agent API call the panel makes for an authenticated
// browser request. The target address comes from the node registry, not here.
type ProxyRequest struct {
	// Method is GET, HEAD, PUT, POST, DELETE or PATCH; anything else is refused.
	Method string
	// NodeID names the node the call targets. A read-only client JWT binds it
	// as both aud (agent:<node>) and node_id, so read-only mode requires it.
	NodeID string
	// Path is the agent path inside /v1/; a query belongs in RawQuery.
	Path string
	// RawQuery is forwarded byte-for-byte; a leading '?' is stripped.
	RawQuery string
	// Header carries only whitelisted entries; anything else is dropped.
	Header http.Header
	// Body is the outbound body; nil means none. A known-length reader gets a
	// Content-Length, otherwise net/http chunks it.
	Body io.Reader
	// BodyBytes, when non-nil, is the outbound body and wins over Body; an
	// approval call must use it, since the token binds these exact bytes.
	BodyBytes []byte
	// Timeout is this call's whole budget — dial to the last body byte. Zero
	// means DefaultTimeout. A route the agent answers only after real work
	// names its own (a Redis backup waits out repl-diskless-sync-delay, a
	// synchronous image pull downloads layers); the caller's context deadline
	// still wins when it is nearer.
	Timeout time.Duration
	// Approval, when non-nil, is the approval this call spends. The BFF mints
	// and signs the token; a nil Approval means no token goes out at all.
	Approval *ApprovalRequest
}

// ProxyResponse is the agent's answer, including the headers §14.3 allows the
// panel to pass on. It is an alias, not a second type.
type ProxyResponse = Response

// Do proxies one agent API call and returns the agent's answer verbatim. A 304
// and a 4xx/5xx status are normal Responses; only transport faults are errors.
// The budget is pr.Timeout (zero means DefaultTimeout) for this call only.
//
// The call runs through the installed Transport; pr.NodeID also travels as the
// transport's routing key, so a tunnel can look its connection up per call.
func (c *Client) Do(ctx context.Context, addr string, pr ProxyRequest) (Response, error) {
	return c.transport.Do(ctx, pr.NodeID, addr, pr)
}

// Stream proxies one long-lived agent request and returns the response with its
// body unread: the caller copies and closes it. It has Do's target/header
// contract but no whole-request deadline, because a log tail lives as long as
// the caller's context does. A transport failure is ErrAgentAPIUnavailable.
func (c *Client) Stream(ctx context.Context, addr string, pr ProxyRequest) (*http.Response, error) {
	return c.transport.Stream(ctx, pr.NodeID, addr, pr)
}

// Inventory proxies GET /v1/inventory. rawQuery is forwarded byte-for-byte so
// `include` and `fresh` keep their agent-side meaning; a 304 is not an error.
func (c *Client) Inventory(ctx context.Context, nodeID, addr, rawQuery, ifNoneMatch string) (Response, error) {
	h := http.Header{}
	h.Set("Accept", "application/json")
	if ifNoneMatch != "" {
		h.Set("If-None-Match", ifNoneMatch)
	}
	return c.Do(ctx, addr, ProxyRequest{
		Method:   http.MethodGet,
		NodeID:   nodeID,
		Path:     "/v1/inventory",
		RawQuery: rawQuery,
		Header:   h,
	})
}

type requestIDKey struct{}

// WithRequestID carries the panel's X-Request-Id to the agent; tests can pin it.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, strings.TrimSpace(id))
}

func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// newRequestID is the fallback correlation token when the caller supplied none.
func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("bff-%d", time.Now().UnixNano())
	}
	return "bff-" + hex.EncodeToString(b[:])
}
