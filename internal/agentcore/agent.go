package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/internal/core/store"
	"saopanel/internal/firewall"
	"saopanel/internal/sshdharden"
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
	TokenFile string // where a panel-issued nct_ credential is persisted, 0600
	DataDir   string // the agent's own directory: the node id is persisted here
	// Root is the panel installation root shared with the panel process. It is
	// where node-level shared data lives (the Redis secret, site/database
	// backups), as distinct from DataDir, the agent's private state slot.
	Root      string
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
	// Tiny is the startup fallback for the low-memory profile; Welcome overrides.
	Tiny bool
	// Now and RSS are test seams for the memory guard.
	Now func() time.Time
	RSS func() int64
	// AppPaths overrides the manifest/apps/unit directories (tests).
	AppPaths *AppPaths
	// Site is where nginx lives and where rendered site files go (M3 S1).
	Site SiteOptions
	// DockerSocket is the local Docker Engine Unix socket. Empty keeps the
	// documented default. The socket is configuration, never an API argument.
	DockerSocket string
	// DB persists the Compose project -> directory mapping; nil still serves
	// default directories but refuses a custom one.
	DB *store.DB
	// APIAddr is the HTTP API base URL reported in Hello (empty: disabled).
	APIAddr string
	// Terminal configures the interactive shell. Zero keeps the defaults:
	// SAOPANEL_TERMINAL_SHELL (or /bin/bash when present, else /bin/sh),
	// two sessions per node, ten minutes idle and thirty minutes total.
	TerminalShell    string
	TerminalMax      int
	TerminalIdle     time.Duration
	TerminalLifetime time.Duration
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

	// jobs are the privileged app runs in flight; appPaths is where this agent
	// looks for manifests, app trees and units.
	jobs      *jobRegistry
	appPaths  appPaths
	site      *SiteManager
	terminals *terminalManager
	ssh       *sshdharden.Manager
	firewall  *firewall.Manager
	docker    *agentDocker

	sendSeq atomic.Uint64
	apiAddr atomic.Value // HTTP API base URL, set before Run (SetAPIAddr)
	// mirrorMode is the normalized GitHub download mode from Welcome ("auto"
	// when no Welcome has arrived). atomic so the scope/job paths can read it
	// while a reconnect applies a new value.
	mirrorMode atomic.Value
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
		dial = defaultDial()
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
	site := NewSiteManager(o.Site, o.Logger)
	// One repair at start, before any job: an older build left the site logs
	// owned by root, and the store's install test opens them before a site save
	// would get the chance to fix them.
	if err := site.Prepare(); err != nil {
		o.Logger.Warn("site log dir", "err", err)
	}
	dockerMgr := newAgentDockerWithDB(agentRoot(o), socketOrDefault(o.DockerSocket), o.DB)
	terminals := newTerminalManager(o)
	// Container terminals attach through the same engine client the docker
	// module uses; a nil client would refuse container sessions.
	terminals.exec = dockerMgr.client
	return &Agent{
		opts:      o,
		log:       o.Logger,
		id:        ensureNodeID(o.DataDir, o.Logger),
		name:      name,
		col:       NewCollector(o.ProcRoot),
		dial:      dial,
		mem:       mem,
		jobs:      newJobRegistry(),
		appPaths:  pathsFromOptions(o),
		site:      site,
		terminals: terminals,
		ssh:       newSSHHardener(o),
		firewall:  newFirewallManager(o),
		docker:    dockerMgr,
	}, nil
}

// NodeID is the stable identity reported in Hello.
func (a *Agent) NodeID() string { return a.id }

// Run dials and keeps the link alive until ctx is cancelled. It never returns
// because of a network error: that is what the backoff is for.
func (a *Agent) Run(ctx context.Context) error {
	rt.Go("agent.ssh.expire", func(ctx context.Context) { a.ssh.ExpiryLoop(ctx, a.log) })
	if a.firewall != nil {
		rt.Go("agent.firewall", func(ctx context.Context) { a.firewall.Run(ctx, a.log) })
	}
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
	conn, err := a.connect(ctx)
	if err != nil {
		return err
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
	a.watchClose(ctx, conn, sessionDone)

	// 1. Hello, then welcome. Both are written before the pump starts so the
	// connection has exactly one writer at a time.
	heartbeat, sampleEvery, credential, tiny, mirrorMode, err := a.handshake(conn)
	if err != nil {
		return err
	}
	a.adoptCredential(credential) // an enrollment-issued nct_ for the next dial
	a.applyProfile(tiny)
	a.setMirrorMode(mirrorMode)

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
	rt.Go("agent.writepump", func(context.Context) { a.writePump(conn, out, sessionDone) })
	rt.Go("agent.pumps", func(context.Context) { a.pumps(out, sessionDone, heartbeat, sampleEvery) })
	err = a.readLoop(ctx, conn, out)
	// A job's only consumer is the panel connection that started it. When that
	// link ends the scope must too: otherwise a panel restart leaves a 256M
	// cap running for the full two hours with nobody reading its frames (the
	// kill -9 acceptance found exactly that orphan).
	a.jobs.cancelAll()
	a.terminals.closeAll("link_closed")
	return err
}

// pumps drives heartbeat and sampling on separate tickers. Coupling them (M0-3)
// meant every liveness ping also paid for a /proc sweep and a full JSON
// snapshot; on a 1C1G box that is pure overhead once sampling drops to 60s.
func (a *Agent) pumps(out chan<- protocol.Frame, done <-chan struct{}, heartbeat, sampleEvery time.Duration) {
	hbT := time.NewTicker(heartbeat)
	snapT := time.NewTicker(sampleEvery)
	defer hbT.Stop()
	defer snapT.Stop()
	for {
		select {
		case <-done:
			return
		case <-hbT.C:
			enqueue(out, protocol.Frame{Type: protocol.TypeHeartbeat, Heartbeat: &protocol.Heartbeat{
				Seq: a.sendSeq.Add(1), AtSec: time.Now().Unix(),
			}})
			// The 8MB budget (05 §M0-5) is a resident-set promise, not a heap
			// promise. Enforce the ceiling, not a schedule: only a process that
			// is actually over budget (or Tiny-idle for 10min) pays for a
			// forced collection.
			if released, rss := a.mem.afterHeartbeat(); released {
				a.log.Info("released heap", "rss_kb", rss/1024, "reason", "budget")
			}
		case <-snapT.C:
			s := a.col.Snapshot()
			enqueue(out, protocol.Frame{Type: protocol.TypeSnapshot, Snapshot: &s})
		}
	}
}

// readLoop consumes panel frames. SetReadDeadline is refreshed on every frame;
// the panel pings each heartbeat, so 40s of silence is a dead link.
func (a *Agent) readLoop(ctx context.Context, conn *websocket.Conn, out chan<- protocol.Frame) error {
	for {
		conn.SetReadDeadline(time.Now().Add(a.opts.ReadIdle))
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read: %w", err)
		}
		switch f.Type {
		case protocol.TypeToolCall:
			if f.ToolCall != nil {
				enqueue(out, a.execTool(ctx, f.ID, f.ToolCall))
			}
		case protocol.TypeJobRun:
			if f.JobRun != nil {
				// Asynchronous: an install takes minutes and the link must keep
				// answering heartbeats while it runs.
				a.handleJobRun(ctx, out, *f.JobRun)
			}
		case protocol.TypeJobCancel:
			if f.JobCancel != nil {
				a.jobs.cancel(f.JobCancel.ID)
			}
		case protocol.TypeTerminalOpen:
			if f.TerminalOpen != nil {
				a.handleTerminalOpen(ctx, out, *f.TerminalOpen)
			}
		case protocol.TypeTerminalInput:
			if f.TerminalInput != nil {
				a.terminals.input(f.TerminalInput.ID, f.TerminalInput.Data)
			}
		case protocol.TypeTerminalResize:
			if f.TerminalResize != nil {
				a.terminals.resize(f.TerminalResize.ID, f.TerminalResize.Cols, f.TerminalResize.Rows)
			}
		case protocol.TypeTerminalClose:
			if f.TerminalClose != nil {
				a.terminals.close(f.TerminalClose.ID, f.TerminalClose.Reason)
			}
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

// execTool answers one tool call: host metrics, and whatever the site file
// implements.
func (a *Agent) execTool(ctx context.Context, id string, call *protocol.ToolCall) protocol.Frame {
	a.mem.touch()
	if frame, ok := a.execSecurityTool(ctx, id, call); ok {
		return frame
	}
	if frame, ok := a.execSiteTool(ctx, id, call); ok {
		return frame
	}
	if frame, ok := a.execRedisTool(ctx, id, call); ok {
		return frame
	}
	if frame, ok := a.execDockerTool(ctx, id, call); ok {
		return frame
	}
	if frame, ok := a.execServiceTool(ctx, id, call); ok {
		return frame
	}
	if call.Tool == "host.info" {
		return hostInfoFrame(id, a.col.Snapshot())
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: false, Code: "tool_not_found", Msg: "agent does not implement " + call.Tool,
	}}
}
