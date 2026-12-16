package agentcore

// One tunnel connection's state machine. serve owns exactly one reader and one
// writer, as tunnel/doc.go requires: the read loop is the only Decoder user,
// writePump is the only Encoder user, and every outbound frame crosses the
// bounded out channel. StreamTracker validates inbound frames only; the
// response side's state is the stream's own flags in tunnel_stream.go.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/internal/tunnel"
)

// tunnelSession is one live /agent/tunnel WebSocket. Its zero value is not
// usable: newTunnelSession wires the registry and the stream semaphore.
type tunnelSession struct {
	c       *TunnelClient
	conn    *websocket.Conn
	tracker *tunnel.StreamTracker
	out     chan tunnel.Frame
	sem     chan struct{}

	mu      sync.Mutex
	streams map[tunnel.StreamID]*tunnelStream
	// dead remembers streams this side already terminated while the panel may
	// still have request-body frames in flight (our ERROR racing its body).
	// Those frames belong to a stream that is already closed, so they are
	// discarded without being observed; delivering them or treating them as a
	// protocol error would punish an honest cancellation race. Entries leave
	// when the peer's terminal frame arrives.
	dead map[tunnel.StreamID]time.Time

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newTunnelSession(c *TunnelClient, conn *websocket.Conn) *tunnelSession {
	s := &tunnelSession{
		c:       c,
		conn:    conn,
		tracker: tunnel.NewStreamTracker(),
		out:     make(chan tunnel.Frame, tunnelFrameQueue),
		streams: make(map[tunnel.StreamID]*tunnelStream),
		dead:    make(map[tunnel.StreamID]time.Time),
	}
	if c.opts.MaxStreams > 0 {
		s.sem = make(chan struct{}, c.opts.MaxStreams)
	}
	return s
}

// serve runs one connection until it breaks or parent is cancelled. It waits
// for the writer and every handler so a reconnect never overlaps two sessions.
func (s *tunnelSession) serve(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	s.ctx, s.cancel = ctx, cancel
	defer cancel()

	s.conn.SetReadLimit(tunnel.MaxFramePayload + 4096)
	// gorilla consumes control frames inside the reader, so the pong handler is
	// the only place a silent-but-alive tunnel can refresh its read deadline.
	s.conn.SetPingHandler(func(data string) error {
		if s.c.opts.ConnIdle > 0 {
			if err := s.conn.SetReadDeadline(time.Now().Add(s.c.opts.ConnIdle)); err != nil {
				return err
			}
		}
		return s.conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(tunnelWriteTimeout))
	})
	if s.c.opts.ConnIdle > 0 {
		s.conn.SetReadDeadline(time.Now().Add(s.c.opts.ConnIdle))
	}

	writerDone := rt.Go("agent.tunnel.write", func(context.Context) { s.writePump(ctx) })
	err := s.readLoop(ctx)
	cancel()
	s.conn.Close()
	<-writerDone
	s.wg.Wait()
	return err
}

// readLoop is the connection's only reader. A clean shutdown while ctx is
// cancelled is success; every other read failure ends the session.
func (s *tunnelSession) readLoop(ctx context.Context) error {
	dec := tunnel.NewDecoder(&tunnelMessageReader{conn: s.conn})
	for {
		f, err := dec.ReadFrame()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return errors.New("tunnel: panel closed the connection")
			}
			return fmt.Errorf("tunnel: read: %w", err)
		}
		if s.c.opts.ConnIdle > 0 {
			s.conn.SetReadDeadline(time.Now().Add(s.c.opts.ConnIdle))
		}
		if err := s.dispatch(f); err != nil {
			return err
		}
	}
}

// dispatch validates one inbound frame and routes it. An inconsistent frame
// ends the connection: continuing would attribute bytes to the wrong stream.
func (s *tunnelSession) dispatch(f tunnel.Frame) error {
	if s.deadFrame(f) {
		return nil
	}
	if err := s.tracker.Observe(f); err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	switch f.Type {
	case tunnel.TypeRequest:
		return s.startStream(f)
	case tunnel.TypeBody:
		return s.deliverBody(f)
	case tunnel.TypeEnd:
		s.endRequest(f.StreamID)
		return nil
	case tunnel.TypeCancel, tunnel.TypeError:
		s.cancelStream(f.StreamID)
		return nil
	default:
		return fmt.Errorf("tunnel: protocol: panel sent %s", f.Type)
	}
}

// startStream admits a REQUEST, or answers it with an ERROR while keeping the
// stream id out of the handler registry.
func (s *tunnelSession) startStream(f tunnel.Frame) error {
	meta, err := f.ParseRequest()
	if err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	if !tunnelAPIPathOK(meta.Path) {
		return s.rejectStream(f.StreamID, "invalid_path", "agent api path must start with /v1/")
	}
	if s.sem == nil {
		return s.spawnStream(f.StreamID, meta)
	}
	select {
	case s.sem <- struct{}{}:
		return s.spawnStream(f.StreamID, meta)
	default:
		return s.rejectStream(f.StreamID, "stream_limit", "tunnel stream limit reached")
	}
}

// spawnStream registers the stream and starts its proxy handler.
func (s *tunnelSession) spawnStream(id tunnel.StreamID, meta tunnel.RequestMeta) error {
	st := newTunnelStream(s, id, meta)
	s.mu.Lock()
	s.streams[id] = st
	s.mu.Unlock()
	s.wg.Add(1)
	rt.Go("agent.tunnel.stream", func(context.Context) {
		defer s.wg.Done()
		defer s.release(st)
		s.c.proxyStream(st)
	})
	return nil
}

// rejectStream terminates a REQUEST this side will not serve. The request body
// may still be in flight, so the id joins the dead set until the peer's END.
func (s *tunnelSession) rejectStream(id tunnel.StreamID, code, msg string) error {
	f, err := tunnel.ErrorFrame(id, tunnel.ErrorMeta{Code: code, Message: tunnelMessage(msg)})
	if err != nil {
		return err
	}
	s.markDead(id)
	return s.send(f)
}

// deliverBody feeds a request BODY frame to its handler. A stream over its
// byte budget is aborted with an ERROR rather than buffered further.
func (s *tunnelSession) deliverBody(f tunnel.Frame) error {
	st := s.stream(f.StreamID)
	if st == nil {
		return nil
	}
	err := st.push(f.Payload)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errTunnelStreamTooLarge):
		s.markDead(f.StreamID)
		st.abort("body_too_large", "tunnel request body exceeds the stream limit")
		return nil
	case errors.Is(err, io.ErrClosedPipe), errors.Is(err, io.ErrUnexpectedEOF):
		return nil
	default:
		return err
	}
}

// endRequest closes the request body pipe.
func (s *tunnelSession) endRequest(id tunnel.StreamID) {
	if st := s.stream(id); st != nil {
		st.endRequest()
	}
}

// cancelStream stops a handler the panel abandoned. CANCEL is idempotent, so a
// missing stream is not an error.
func (s *tunnelSession) cancelStream(id tunnel.StreamID) {
	if st := s.stream(id); st != nil {
		st.cancelByPeer()
	}
}

// release retires a finished handler: stop the clocks, forget the tracker
// state, and free the concurrency slot. A stream whose request body never
// ended stays in the dead set until the panel's END or CANCEL arrives.
func (s *tunnelSession) release(st *tunnelStream) {
	st.close()
	s.mu.Lock()
	delete(s.streams, st.id)
	if !st.requestEnded.Load() {
		s.markDeadLocked(st.id)
	}
	s.mu.Unlock()
	s.tracker.Forget(st.id)
	if s.sem != nil {
		<-s.sem
	}
}

// deadFrame consumes frames that belong to a stream this side already ended.
// The peer's terminal frame retires the id; body frames are dropped. A REQUEST
// naming a dead id means the peer reused an id it never terminated, so it is
// left to StreamTracker, which either rejects it as a duplicate or, if the old
// state is gone, accepts it as a fresh stream.
func (s *tunnelSession) deadFrame(f tunnel.Frame) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.dead[f.StreamID]; !ok {
		return false
	}
	switch f.Type {
	case tunnel.TypeRequest:
		delete(s.dead, f.StreamID)
		return false
	case tunnel.TypeEnd, tunnel.TypeCancel, tunnel.TypeError:
		delete(s.dead, f.StreamID)
		s.tracker.Forget(f.StreamID)
	}
	return true
}

// markDead records an early-terminated stream for the read loop.
func (s *tunnelSession) markDead(id tunnel.StreamID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markDeadLocked(id)
}

// markDeadLocked bounds the dead set: a peer that opens thousands of streams
// without ever ending them cannot grow memory without limit.
func (s *tunnelSession) markDeadLocked(id tunnel.StreamID) {
	if len(s.dead) >= 256 {
		for old := range s.dead {
			s.tracker.Forget(old)
		}
		s.dead = make(map[tunnel.StreamID]time.Time)
	}
	s.dead[id] = time.Now()
}

// stream looks a live stream up.
func (s *tunnelSession) stream(id tunnel.StreamID) *tunnelStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[id]
}

// send queues one outbound frame. The writer pump is the only socket writer.
func (s *tunnelSession) send(f tunnel.Frame) error {
	select {
	case s.out <- f:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

// writePump is the socket's only writer. A frame is one binary message; the
// panel reads one frame per message, but the decoder accepts batching too.
func (s *tunnelSession) writePump(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-s.out:
			if err := s.writeFrame(f); err != nil {
				s.conn.Close() // the reader sees it and ends the session
				return
			}
		}
	}
}

// writeFrame writes exactly one tunnel frame as one WebSocket message.
func (s *tunnelSession) writeFrame(f tunnel.Frame) error {
	s.conn.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
	w, err := s.conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return err
	}
	if err := tunnel.NewEncoder(w).WriteFrame(f); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// tunnelMessageReader concatenates WebSocket data messages into the byte
// stream the tunnel Decoder expects, so a frame may span or share messages.
type tunnelMessageReader struct {
	conn *websocket.Conn
	cur  io.Reader
}

func (r *tunnelMessageReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			_, next, err := r.conn.NextReader()
			if err != nil {
				return 0, err
			}
			r.cur = next
		}
		n, err := r.cur.Read(p)
		if errors.Is(err, io.EOF) {
			r.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}
