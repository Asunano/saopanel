package nodehub

// One live /agent/tunnel connection. The panel side has exactly one reader (the
// Decoder over WebSocket messages) and one writer (writePump over the out
// channel), as internal/tunnel/doc.go requires. StreamTracker observes frames in
// both directions, so a RESPONSE for an unknown stream or a body after END ends
// the connection instead of being attributed to the wrong exchange.
//
// A stream the panel ended locally is remembered in the dead set until the
// agent's terminal frame arrives: a local cancel racing an in-flight BODY must
// not turn into a protocol violation.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/internal/tunnel"
)

// tunnelConn is one authenticated tunnel socket.
type tunnelConn struct {
	hub    *TunnelHub
	conn   *websocket.Conn
	nodeID string

	tracker *tunnel.StreamTracker
	out     chan tunnel.Frame
	sem     chan struct{}
	seq     atomic.Uint64

	mu      sync.Mutex
	streams map[tunnel.StreamID]*TunnelStream
	dead    map[tunnel.StreamID]time.Time

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup
}

func newTunnelConn(h *TunnelHub, conn *websocket.Conn, nodeID string) *tunnelConn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &tunnelConn{
		ctx:     ctx,
		cancel:  cancel,
		hub:     h,
		conn:    conn,
		nodeID:  nodeID,
		tracker: tunnel.NewStreamTracker(),
		out:     make(chan tunnel.Frame, tunnelFrameQueue),
		streams: make(map[tunnel.StreamID]*TunnelStream),
		dead:    make(map[tunnel.StreamID]time.Time),
		done:    make(chan struct{}),
	}
	if h.max > 0 {
		c.sem = make(chan struct{}, h.max)
	}
	return c
}

// alive reports whether serve is still running.
func (c *tunnelConn) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// serve owns the connection until it breaks. It waits for the writer and the
// parent watcher; stream goroutines need no wait because each one owns its own
// stream state and unblocks from the closed connection, never from the next
// session's socket.
func (c *tunnelConn) serve(parent context.Context) {
	c.conn.SetReadLimit(tunnel.MaxFramePayload + 4096)
	c.installHandlers()
	c.wg.Add(1)
	rt.Go("nodehub.tunnel.parent", func(context.Context) {
		defer c.wg.Done()
		c.watchParent(parent)
	})
	writer := rt.Go("nodehub.tunnel.write", func(context.Context) { c.writePump(c.ctx) })
	ping := rt.Go("nodehub.tunnel.ping", func(context.Context) { c.pingLoop(c.ctx) })
	err := c.readLoop(c.ctx)
	if err != nil && c.ctx.Err() == nil && !isNormalClose(err) {
		c.hub.log.Debug("agent tunnel read ended", "node", c.nodeID, "err", err)
	}
	c.shutdown(err)
	<-writer
	<-ping
	c.wg.Wait()
}

// watchParent closes the tunnel when the request that opened it goes away, for
// example on a server shutdown. It exits with the connection otherwise.
func (c *tunnelConn) watchParent(parent context.Context) {
	select {
	case <-parent.Done():
		c.shutdown(parent.Err())
	case <-c.ctx.Done():
	}
}

// installHandlers wires deadlines and control frames. gorilla answers pings
// itself; the pong handler is what keeps a quiet-but-alive tunnel's read
// deadline fresh while the panel's own ping keeps NAT mappings open.
func (c *tunnelConn) installHandlers() {
	if c.hub.connIdle > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.hub.connIdle))
	}
	c.conn.SetPingHandler(func(data string) error {
		c.refreshReadDeadline()
		return c.conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(tunnelWriteTimeout))
	})
	c.conn.SetPongHandler(func(string) error {
		c.refreshReadDeadline()
		return nil
	})
}

func (c *tunnelConn) refreshReadDeadline() {
	if c.hub.connIdle > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.hub.connIdle))
	}
}

// shutdown ends the socket once and fails every in-flight stream, so no caller
// waits for a response that can no longer arrive.
func (c *tunnelConn) shutdown(cause error) {
	c.once.Do(func() {
		close(c.done)
		c.cancel()
		_ = c.conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(tunnelWriteTimeout))
		c.conn.Close()
		c.failStreams(cause)
	})
}

// failStreams finishes every open stream with the connection failure.
func (c *tunnelConn) failStreams(cause error) {
	if cause == nil {
		cause = errTunnelClosed
	}
	c.mu.Lock()
	live := make([]*TunnelStream, 0, len(c.streams))
	for _, st := range c.streams {
		live = append(live, st)
	}
	c.mu.Unlock()
	err := &tunnelError{code: tunnelCodeClosed, err: cause}
	for _, st := range live {
		st.failPeer(err)
	}
}

// readLoop is the connection's only reader.
func (c *tunnelConn) readLoop(ctx context.Context) error {
	dec := tunnel.NewDecoder(&tunnelMessageReader{conn: c.conn})
	for {
		f, err := dec.ReadFrame()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("tunnel: read: %w", err)
		}
		c.refreshReadDeadline()
		if err := c.dispatch(f); err != nil {
			return err
		}
	}
}

// openStream sends the REQUEST and registers the stream before the agent can
// answer, so a fast RESPONSE never races the registry insert.
func (c *tunnelConn) openStream(ctx context.Context, meta tunnel.RequestMeta) (*TunnelStream, error) {
	id := tunnel.StreamID("p-" + fmt.Sprint(c.seq.Add(1)))
	frame, err := tunnel.RequestFrame(id, meta)
	if err != nil {
		return nil, err
	}
	if c.sem != nil {
		select {
		case c.sem <- struct{}{}:
		default:
			return nil, ErrTunnelBusy
		}
	}
	st := newTunnelStream(c, ctx, id, meta)
	c.mu.Lock()
	c.streams[id] = st
	c.mu.Unlock()
	if err := c.sendTracked(frame); err != nil {
		st.finish(err)
		return nil, err
	}
	if !c.alive() {
		st.finish(errTunnelClosed)
		return nil, ErrTunnelUnavailable
	}
	st.start()
	return st, nil
}

// stream looks a live stream up.
func (c *tunnelConn) stream(id tunnel.StreamID) *TunnelStream {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams[id]
}

// forget retires a finished stream: remove it, drop its tracker state and free
// its concurrency slot.
func (c *tunnelConn) forget(st *TunnelStream) {
	c.mu.Lock()
	if c.streams[st.id] == st {
		delete(c.streams, st.id)
	}
	c.mu.Unlock()
	c.tracker.Forget(st.id)
	if c.sem != nil {
		select {
		case <-c.sem:
		default:
		}
	}
}

// sendTracked observes an outbound frame in the shared tracker and queues it.
// Observation first means the local side's own state is consistent before the
// peer can answer.
func (c *tunnelConn) sendTracked(f tunnel.Frame) error {
	if err := c.tracker.Observe(f); err != nil {
		return err
	}
	return c.send(f)
}
