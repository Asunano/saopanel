package agentcore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// Link tuning. The panel dictates the heartbeat in Welcome; these are the
// fallbacks and the reconnect envelope required by 05 §M0-3.
const (
	defaultHeartbeat = 10 * time.Second
	minBackoff       = time.Second
	maxBackoff       = 30 * time.Second
	dialTimeout      = 10 * time.Second
	handshakeTimeout = 10 * time.Second
	writeTimeout     = 10 * time.Second
	// readIdle is how long the agent tolerates silence before assuming a dead
	// link. The panel pings every heartbeat, so silence means the socket is
	// half-open (agent was frozen, NAT dropped the mapping, …).
	readIdle = 40 * time.Second
)

// DialFunc opens the WebSocket. Injected in tests; nil means the real dialer.
type DialFunc func(ctx context.Context, url string, hdr http.Header) (*websocket.Conn, *http.Response, error)

// Options configures an Agent.
type Options struct {
	Server    string // ws:// or wss:// URL of the panel's /agent endpoint
	Token     string // node token, sent as "Authorization: Bearer …"
	DataDir   string // where the node id is persisted
	Logger    *slog.Logger
	Version   string
	Dial      DialFunc
	Heartbeat time.Duration
	// SampleEvery is the fallback metrics cadence when the panel's welcome
	// frame does not specify one (05 §M0-5: 60s in the tiny profile).
	SampleEvery time.Duration
	// ReadIdle is how long the agent tolerates silence before assuming a dead
	// link. Tests shorten it; zero keeps the 40s default.
	ReadIdle time.Duration
	// ProcRoot overrides /proc (tests).
	ProcRoot string
	// Tiny enables the low-memory profile (05 §M0-5): smaller GOGC and an
	// idle-based heap release.
	Tiny bool
	// Now and RSS are test seams for the memory guard.
	Now func() time.Time
	RSS func() int64
}

// Agent owns the outbound link. One agent == one node.
type Agent struct {
	opts Options
	log  *slog.Logger
	id   string
	name string
	col  *Collector
	dial DialFunc
	mem  *memGuard

	sendSeq atomic.Uint64
}

// New prepares an agent. The node id is stable across restarts so the panel
// keeps one row per machine instead of one per reconnect.
func New(o Options) (*Agent, error) {
	if o.Server == "" {
		return nil, errors.New("agent: server URL is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = defaultHeartbeat
	}
	if o.SampleEvery <= 0 {
		o.SampleEvery = o.Heartbeat
	}
	if o.ReadIdle <= 0 {
		o.ReadIdle = readIdle
	}
	dial := o.Dial
	if dial == nil {
		d := &websocket.Dialer{
			HandshakeTimeout: dialTimeout,
			Proxy:            http.ProxyFromEnvironment,
			ReadBufferSize:   1024,
			WriteBufferSize:  1024,
		}
		dial = func(ctx context.Context, url string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
			return d.DialContext(ctx, url, hdr)
		}
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "unknown"
	}
	mem := newMemGuard(o.Tiny)
	if o.Now != nil {
		mem.now = o.Now
	}
	if o.RSS != nil {
		mem.rss = o.RSS
	}
	return &Agent{
		opts: o,
		log:  o.Logger,
		id:   ensureNodeID(o.DataDir, o.Logger),
		name: name,
		col:  NewCollector(o.ProcRoot),
		dial: dial,
		mem:  mem,
	}, nil
}

// NodeID is the stable identity reported in Hello.
func (a *Agent) NodeID() string { return a.id }

// Run dials and keeps the link alive until ctx is cancelled. It never returns
// because of a network error: that is what the backoff is for.
func (a *Agent) Run(ctx context.Context) error {
	backoff := minBackoff
	for {
		startedAt := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return nil
		}

		// A session that survived a heartbeat is evidence the link works, so
		// the next failure starts from the bottom of the envelope again.
		if time.Since(startedAt) > a.opts.Heartbeat {
			backoff = minBackoff
		}
		delay := jitter(backoff)
		a.log.Warn("link down", "err", err, "retry_in", delay.Round(time.Millisecond), "server", a.opts.Server)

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

// session runs one WebSocket connection end to end: handshake, full snapshot,
// heartbeat and tool calls. It returns when the link breaks or ctx is done.
func (a *Agent) session(ctx context.Context) error {
	hdr := http.Header{}
	// The token must never ride in the URL: it would land in proxy access logs,
	// in `ps` output of a reverse proxy and in shell history.
	hdr.Set("Authorization", "Bearer "+a.opts.Token)
	hdr.Set("User-Agent", "saopanel-agent/"+a.opts.Version)

	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	conn, resp, err := a.dial(dialCtx, a.opts.Server, hdr)
	cancel()
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial: %w (http %d)", err, resp.StatusCode)
		}
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)
	// A quiet node only receives pings. gorilla consumes control frames inside
	// ReadJSON without returning, so without this handler the read deadline
	// expires after 40s and the agent reconnects forever (found by the M0-5
	// soak: one reconnect every ~41s). Extend the deadline and answer the pong.
	conn.SetPingHandler(func(appData string) error {
		if err := conn.SetReadDeadline(time.Now().Add(a.opts.ReadIdle)); err != nil {
			return err
		}
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(writeTimeout))
	})

	sessionDone := make(chan struct{})
	defer close(sessionDone)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close() // unblocks the reader on shutdown
		case <-sessionDone:
		}
	}()

	// 1. Hello, then welcome. Both are written before the pump starts so the
	// connection has exactly one writer at a time.
	hello := protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
		Protocol:     protocol.Version,
		NodeID:       a.id,
		Name:         a.name,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		AgentVersion: a.opts.Version,
		StartedAt:    time.Now().Unix(),
	}}
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if err := conn.WriteJSON(hello); err != nil {
		return fmt.Errorf("hello: %w", err)
	}

	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		return fmt.Errorf("welcome: %w", err)
	}
	if frame.Type != protocol.TypeWelcome || frame.Welcome == nil {
		return fmt.Errorf("handshake: expected welcome, got %q", frame.Type)
	}
	heartbeat := a.opts.Heartbeat
	if frame.Welcome.HeartbeatSec > 0 {
		heartbeat = time.Duration(frame.Welcome.HeartbeatSec) * time.Second
	}
	// Metrics cadence is owned by the panel's profile: a tiny panel asks for
	// one snapshot a minute, a standard one every 10s. Liveness stays on the
	// heartbeat, so a missed sample never marks the node offline.
	sampleEvery := a.opts.SampleEvery
	if frame.Welcome.SampleSec > 0 {
		sampleEvery = time.Duration(frame.Welcome.SampleSec) * time.Second
	}

	// 2. Full snapshot right after the handshake. On a reconnect this is what
	// repairs whatever the panel missed while the link was down.
	snap := a.col.Snapshot()
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeSnapshot, Snapshot: &snap}); err != nil {
		return fmt.Errorf("initial snapshot: %w", err)
	}
	a.log.Info("link up", "node_id", a.id, "heartbeat", heartbeat,
		"sample_every", sampleEvery, "server", a.opts.Server)

	// 3. Writer pump: every write after the handshake goes through one channel,
	// so heartbeat, snapshot and tool results can never interleave on the wire.
	out := make(chan protocol.Frame, 8)
	go a.writePump(conn, out, sessionDone)

	// 4. Heartbeat and sampling are separate cadences. Coupling them (M0-3)
	// meant every liveness ping also paid for a /proc sweep and a full JSON
	// snapshot; on a 1C1G box that is pure overhead once sampling drops to 60s.
	go func() {
		hbT := time.NewTicker(heartbeat)
		snapT := time.NewTicker(sampleEvery)
		defer hbT.Stop()
		defer snapT.Stop()
		for {
			select {
			case <-sessionDone:
				return
			case <-hbT.C:
				hb := protocol.Frame{Type: protocol.TypeHeartbeat, Heartbeat: &protocol.Heartbeat{
					Seq: a.sendSeq.Add(1), AtSec: time.Now().Unix(),
				}}
				enqueue(out, hb)

				// The 8MB budget (05 §M0-5) is a resident-set promise, not a
				// heap promise. Enforce the ceiling, not a schedule: only a
				// process that is actually over 7MB (or Tiny-idle for 10min)
				// pays for a forced collection.
				if released, rss := a.mem.afterHeartbeat(); released {
					a.log.Info("released heap", "rss_kb", rss/1024, "reason", "budget")
				}
			case <-snapT.C:
				s := a.col.Snapshot()
				enqueue(out, protocol.Frame{Type: protocol.TypeSnapshot, Snapshot: &s})
			}
		}
	}()

	// 5. Reader: frames from the panel. SetReadDeadline is refreshed on every
	// frame; the panel pings each heartbeat, so 40s of silence is a dead link.
	for {
		conn.SetReadDeadline(time.Now().Add(a.opts.ReadIdle))
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read: %w", err)
		}
		if f.Type == protocol.TypeToolCall && f.ToolCall != nil {
			enqueue(out, a.execTool(f.ID, f.ToolCall))
		}
	}
}

// writePump is the socket's only writer.
func (a *Agent) writePump(conn *websocket.Conn, out <-chan protocol.Frame, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case f, ok := <-out:
			if !ok {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := conn.WriteJSON(f); err != nil {
				conn.Close() // reader sees the error and the session ends
				return
			}
		}
	}
}

// execTool answers one tool call. Only host.info exists in M0-3.
func (a *Agent) execTool(id string, call *protocol.ToolCall) protocol.Frame {
	a.mem.touch()
	switch call.Tool {
	case "host.info":
		snap := a.col.Snapshot()
		raw, err := json.Marshal(snap)
		if err != nil {
			return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
				OK: false, Code: "internal", Msg: err.Error(),
			}}
		}
		return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{OK: true, Data: raw}}
	default:
		return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
			OK: false, Code: "tool_not_found", Msg: "agent does not implement " + call.Tool,
		}}
	}
}

// enqueue never blocks: a full queue means the socket is stuck, and dropping a
// metrics frame is better than stalling the reader.
func enqueue(out chan<- protocol.Frame, f protocol.Frame) {
	select {
	case out <- f:
	default:
	}
}

// ensureNodeID loads or creates <dataDir>/agent.id. A read-only data dir is not
// fatal: the agent still works, it just gets a new identity per start.
func ensureNodeID(dir string, log *slog.Logger) string {
	if dir != "" {
		path := filepath.Join(dir, "agent.id")
		if raw, err := os.ReadFile(path); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				return id
			}
		}
		if err := os.MkdirAll(dir, 0o700); err == nil {
			id := randomID()
			if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err == nil {
				return id
			}
		}
		if log != nil {
			log.Warn("cannot persist node id, using a per-process one", "dir", dir)
		}
	}
	return randomID()
}

func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
