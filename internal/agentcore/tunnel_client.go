package agentcore

// The agent half of P8-2's cross-host tunnel. The panel hosts `/agent/tunnel`
// and is the tunnel endpoint; this file is the outbound WebSocket client. It
// dials that route with the node credential, receives tunnel.REQUEST frames,
// and hands each one to tunnel_proxy.go, which replays it against this node's
// own loopback HTTP API and streams the answer back as RESPONSE/BODY/END.
//
// The client never listens and never proxies another node: NodeID binding is
// the panel's job (it authenticates the nct and binds the connection to that
// node). What this side must guarantee is protocol state: every inbound frame
// is validated by tunnel.StreamTracker, so a body for an unknown stream, a
// body after END or a stray RESPONSE closes the connection instead of being
// delivered. See tunnel_session.go for that state machine.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/paths"
)

// Tunnel defaults. A stream is a whole upload or download, so the byte cap is
// a stream cap, not a frame cap: frames stay at tunnel.MaxFramePayload (1 MiB).
// Negative values on the options disable a limit.
const (
	defaultTunnelMaxStreams     = 16
	defaultTunnelMaxStreamBytes = int64(8 << 30)
	defaultTunnelIdleTimeout    = 2 * time.Minute
	defaultTunnelTotalTimeout   = 4 * time.Hour
	defaultTunnelConnIdle       = 5 * time.Minute

	tunnelDialTimeout  = 10 * time.Second
	tunnelWriteTimeout = 10 * time.Second
	// tunnelFrameQueue bounds how far one fast stream can run ahead of the
	// socket before its reader blocks; that blocking is the backpressure.
	tunnelFrameQueue = 64
	// tunnelBodyChunk is the response read size. Frames stay well below
	// tunnel.MaxFramePayload so one slow frame never monopolizes the writer.
	tunnelBodyChunk = 64 << 10

	tunnelAgentSuffix = "/agent"
	tunnelRouteSuffix = "/tunnel"
	tunnelAPIPrefix   = "/v1/"
)

// TunnelOptions configures a TunnelClient. Server and Token are the same values
// the control link uses; APIAddr is the loopback listener the tunnel proxies to.
type TunnelOptions struct {
	// Server is the control link URL the agent already uses (ws:// or wss://,
	// path /agent). The tunnel URL is derived from it.
	Server string
	// Token is the node credential sent as "Authorization: Bearer …". It never
	// rides in the URL.
	Token string
	// NodeToken, when set, wins over Token. The control link may rotate the
	// credential after enrollment, so P8-2b passes a live getter.
	NodeToken func() string
	Version   string
	// APIAddr is this agent's loopback HTTP base ("http://127.0.0.1:7443").
	// Empty keeps the documented default listener.
	APIAddr string
	// APITokenFile is the local-admin token file (etc/agent/api.token).
	// APIToken, when set, replaces the file read.
	APITokenFile string
	APIToken     func() (string, error)
	Logger       *slog.Logger
	// Dial is the WebSocket dialer; nil uses the production one. Tests inject
	// it to observe the handshake headers.
	Dial DialFunc

	// MaxStreams bounds concurrent proxy handlers per connection.
	MaxStreams int
	// MaxStreamBytes bounds one stream in either direction (default 8 GiB).
	MaxStreamBytes int64
	// IdleTimeout aborts a stream with no request/response activity.
	IdleTimeout time.Duration
	// TotalTimeout bounds one whole stream.
	TotalTimeout time.Duration
	// ConnIdle closes a connection that has been silent this long. The panel
	// pings, so silence means a dead socket. Zero keeps the default; negative
	// disables the deadline.
	ConnIdle time.Duration
}

// TunnelClient dials the panel tunnel and serves streams until ctx is done. It
// is safe to construct one per process; Run owns no state a caller must reset.
type TunnelClient struct {
	opts   TunnelOptions
	log    *slog.Logger
	url    string
	base   string
	dialFn DialFunc
	http   *http.Client
}

// NewTunnelClient validates the options and prepares the client. It dials
// nothing: Run does that, with the same backoff envelope as the control link.
func NewTunnelClient(o TunnelOptions) (*TunnelClient, error) {
	if strings.TrimSpace(o.Server) == "" {
		return nil, errors.New("tunnel: server URL is required")
	}
	wsURL, err := DeriveTunnelURL(o.Server)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(o.Token) == "" && o.NodeToken == nil {
		return nil, errors.New("tunnel: node token is required")
	}
	base, err := tunnelAPIBase(o.APIAddr)
	if err != nil {
		return nil, err
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxStreams == 0 {
		o.MaxStreams = defaultTunnelMaxStreams
	}
	if o.MaxStreamBytes == 0 {
		o.MaxStreamBytes = defaultTunnelMaxStreamBytes
	}
	if o.IdleTimeout == 0 {
		o.IdleTimeout = defaultTunnelIdleTimeout
	}
	if o.TotalTimeout == 0 {
		o.TotalTimeout = defaultTunnelTotalTimeout
	}
	if o.ConnIdle == 0 {
		o.ConnIdle = defaultTunnelConnIdle
	}
	if o.Dial == nil {
		o.Dial = defaultDial()
	}
	return &TunnelClient{
		opts:   o,
		log:    o.Logger,
		url:    wsURL,
		base:   base,
		dialFn: o.Dial,
		http:   tunnelHTTPClient(),
	}, nil
}

// TunnelURL is the derived /agent/tunnel endpoint, exposed for logs and tests.
func (c *TunnelClient) TunnelURL() string { return c.url }

// DeriveTunnelURL turns the control link URL into the tunnel route:
// ws://host/agent -> ws://host/agent/tunnel (wss likewise). A URL with any
// other path is a configuration error rather than a silent rewrite.
func DeriveTunnelURL(server string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil {
		return "", fmt.Errorf("tunnel: server URL: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return "", fmt.Errorf("tunnel: server URL %q must use ws or wss", server)
	}
	if u.Host == "" {
		return "", fmt.Errorf("tunnel: server URL %q has no host", server)
	}
	if u.User != nil {
		return "", errors.New("tunnel: server URL must not carry user info")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("tunnel: server URL must not carry a query or fragment")
	}
	path := strings.TrimRight(u.Path, "/")
	switch path {
	case "":
		path = tunnelAgentSuffix
	case tunnelAgentSuffix:
	default:
		return "", fmt.Errorf("tunnel: server URL path %q must be %s", u.Path, tunnelAgentSuffix)
	}
	u.Path = path + tunnelRouteSuffix
	return u.String(), nil
}

// tunnelAPIBase validates the proxy target. It must be plain HTTP on loopback:
// this side injects the local-admin token, so a remote target would leak it.
func tunnelAPIBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "http://" + apiListenDefault, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("tunnel: agent api address: %w", err)
	}
	if u.Scheme != "http" {
		return "", fmt.Errorf("tunnel: agent api address %q must use http", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("tunnel: agent api address %q must be a bare base URL", raw)
	}
	if p := strings.TrimRight(u.EscapedPath(), "/"); p != "" {
		return "", fmt.Errorf("tunnel: agent api address %q must not carry a path", raw)
	}
	if !tunnelLoopbackHost(u.Hostname()) {
		return "", fmt.Errorf("tunnel: agent api address %q is not loopback", raw)
	}
	return "http://" + u.Host, nil
}

// tunnelLoopbackHost accepts localhost, 127/8 and ::1. A name is never
// resolved: a DNS entry could point at another machine tomorrow.
func tunnelLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// tunnelHTTPClient is the proxy client. It has no whole-client timeout: the
// per-stream context owns the budget, and an SSE response may live for hours.
func tunnelHTTPClient() *http.Client {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		// Never transcode: the panel forwards the bytes and headers it gets,
		// so a transparent gzip would make Content-Encoding disagree with the
		// body the panel receives.
		DisableCompression: true,
	}
	return &http.Client{Transport: tr}
}

// Run keeps the tunnel connected until ctx is cancelled. A network failure is
// expected traffic: it reconnects with jitter and never returns the error.
func (c *TunnelClient) Run(ctx context.Context) error {
	backoff := minBackoff
	for {
		started := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) > time.Minute {
			backoff = minBackoff
		}
		delay := jitter(backoff)
		c.log.Warn("tunnel down", "err", err, "retry_in", delay.Round(time.Millisecond), "url", c.url)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// session runs one tunnel connection end to end.
func (c *TunnelClient) session(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return newTunnelSession(c, conn).serve(ctx)
}

// dial opens the tunnel. The node credential travels in the Authorization
// header only; a token in the URL would land in proxy logs and process lists.
func (c *TunnelClient) dial(ctx context.Context) (*websocket.Conn, error) {
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+c.nodeToken())
	hdr.Set("User-Agent", "saopanel-agent-tunnel/"+c.opts.Version)

	dialCtx, cancel := context.WithTimeout(ctx, tunnelDialTimeout)
	defer cancel()
	conn, resp, err := c.dialFn(dialCtx, c.url, hdr)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("tunnel dial: %w (http %d)", err, resp.StatusCode)
		}
		return nil, fmt.Errorf("tunnel dial: %w", err)
	}
	return conn, nil
}

// nodeToken returns the current credential. NodeToken wins when the control
// link rotates it after an enrollment handshake.
func (c *TunnelClient) nodeToken() string {
	if c.opts.NodeToken != nil {
		if token := strings.TrimSpace(c.opts.NodeToken()); token != "" {
			return token
		}
	}
	return strings.TrimSpace(c.opts.Token)
}

// apiToken reads the local-admin token. It is read per stream instead of
// cached, so rotation needs no reconnect; the file is tiny.
func (c *TunnelClient) apiToken() (string, error) {
	if c.opts.APIToken != nil {
		token, err := c.opts.APIToken()
		if err != nil {
			return "", err
		}
		token = strings.TrimSpace(token)
		if token == "" {
			return "", errors.New("tunnel: agent API token is empty")
		}
		return token, nil
	}
	path := strings.TrimSpace(c.opts.APITokenFile)
	if path == "" {
		path = paths.AgentAPIToken()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", errors.New("tunnel: agent API token file is empty")
	}
	return token, nil
}
