package nodehub

// One multiplexed exchange on a panel tunnel. The panel opens it with REQUEST,
// streams the request body as BODY/END frames, and consumes the agent's
// RESPONSE/BODY/END. The request body is read from the caller (io.Reader) and
// the response body is written to an io.Pipe, so neither direction is ever
// buffered whole: a multi-gigabyte download is forwarded chunk by chunk.
//
// A stream has one owner: the body pump owned by StartBody and the connection's
// read loop hand bytes to each other only through the pipe and the frame
// channel. Timers (idle and total) and the caller's context terminate the
// stream with an ERROR or CANCEL and unblock every waiter.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"saopanel/internal/core/rt"
	"saopanel/internal/tunnel"
)

// Tunnel protocol codes the agent and the panel exchange in ERROR frames. They
// are stable tokens, not sentences; the panel transport maps them to its own
// error classes.
const (
	tunnelCodeClosed       = "tunnel_closed"
	tunnelCodeCanceled     = "canceled"
	tunnelCodeBodyTooLarge = "body_too_large"
	tunnelCodeIdleTimeout  = "idle_timeout"
	tunnelCodeTotalTimeout = "total_timeout"
	tunnelCodeFrame        = "frame_invalid"
)

var (
	// errTunnelClosed means the panel abandoned the stream or the connection
	// went away before the response finished.
	errTunnelClosed = errors.New("nodehub: tunnel stream closed")
	// errTunnelPeerCanceled means the agent sent CANCEL or ERROR.
	errTunnelPeerCanceled = errors.New("nodehub: tunnel canceled by the agent")
	// errTunnelIdleTimeout and errTunnelTotalTimeout are the stream budgets.
	errTunnelIdleTimeout  = errors.New("nodehub: tunnel stream idle timeout")
	errTunnelTotalTimeout = errors.New("nodehub: tunnel stream total timeout")
	// errTunnelStreamTooLarge is the per-stream byte cap, in either direction.
	errTunnelStreamTooLarge = errors.New("nodehub: tunnel stream byte limit exceeded")
)

// tunnelError carries a protocol code alongside the Go cause. The bff transport
// reads TunnelCode through a small interface, so the code mapping lives in the
// data plane while the codes stay here.
type tunnelError struct {
	code string
	err  error
}

func (e *tunnelError) Error() string {
	if e == nil {
		return ""
	}
	if e.err == nil {
		return e.code
	}
	return e.code + ": " + e.err.Error()
}

func (e *tunnelError) Unwrap() error { return e.err }

// TunnelCode returns the wire code this failure came from.
func (e *tunnelError) TunnelCode() string { return e.code }

// TunnelStream is one multiplexed exchange. It is created by
// TunnelHub.OpenTunnel and owned by the caller until Close.
type TunnelStream struct {
	c  *tunnelConn
	id tunnel.StreamID

	ctx context.Context

	bodyR *io.PipeReader
	bodyW *io.PipeWriter

	respReady chan struct{}
	done      chan struct{}

	mu       sync.Mutex
	resp     *tunnel.ResponseMeta
	finished bool
	terminal error

	finishOnce sync.Once
	sent       atomic.Int64
	received   atomic.Int64

	idle  *streamTimer
	total *streamTimer
}

// newTunnelStream builds the pipes and the response handshake. The clock starts
// in start, after the REQUEST is on the wire, so a timer can never fire for a
// stream the agent has not seen yet. The idle window is the REQUEST's override
// when it carries one (a call with its own budget names it), otherwise the hub
// default.
func newTunnelStream(c *tunnelConn, parent context.Context, id tunnel.StreamID,
	meta tunnel.RequestMeta) *TunnelStream {
	s := &TunnelStream{
		c:         c,
		id:        id,
		ctx:       parent,
		respReady: make(chan struct{}),
		done:      make(chan struct{}),
	}
	s.bodyR, s.bodyW = io.Pipe()
	s.idle = newStreamTimer(tunnel.IdleWindow(c.hub.idle, meta.IdleTimeoutMS), func() {
		s.failLocal(tunnelCodeIdleTimeout, "tunnel stream idle timeout", errTunnelIdleTimeout)
	})
	s.total = newStreamTimer(c.hub.total, func() {
		s.failLocal(tunnelCodeTotalTimeout, "tunnel stream total timeout", errTunnelTotalTimeout)
	})
	return s
}

// start arms the stream: the idle/total clocks and the context watcher that
// turns a caller cancel or deadline into a tunnel CANCEL.
func (s *TunnelStream) start() {
	s.idle.start()
	s.total.start()
	rt.Go("nodehub.tunnel.ctx", func(context.Context) { s.watchContext() })
}

// watchContext terminates the stream when the caller's context ends.
func (s *TunnelStream) watchContext() {
	select {
	case <-s.ctx.Done():
		s.failContext(context.Cause(s.ctx))
	case <-s.done:
	}
}

// failContext maps a caller cancel/deadline to the tunnel's cancel path. The
// cause is wrapped so the transport can still tell a deadline from a cancel.
func (s *TunnelStream) failContext(cause error) {
	if cause == nil {
		s.closeLocal(errTunnelClosed)
		return
	}
	s.closeLocal(fmt.Errorf("%w: %v", cause, errTunnelClosed))
}

// StartBody streams the request body as BODY frames followed by END. A nil body
// sends only END, which the protocol requires even for a bodyless request. The
// pump blocks on the reader, and that blocking is flow control toward the agent.
func (s *TunnelStream) StartBody(body io.Reader) {
	if body == nil {
		s.endRequest()
		return
	}
	rt.Go("nodehub.tunnel.body", func(context.Context) { s.pumpBody(body) })
}

// pumpBody is the request-side writer. It stops silently when the stream was
// closed underneath it; the stream's terminal state is already decided.
func (s *TunnelStream) pumpBody(body io.Reader) {
	buf := make([]byte, tunnelBodyChunk)
	for {
		n, err := body.Read(buf)
		if n > 0 && !s.sendChunk(buf[:n]) {
			return
		}
		if errors.Is(err, io.EOF) {
			s.endRequest()
			return
		}
		if err != nil {
			s.failLocal("request_body_failed", "tunnel request body failed", err)
			return
		}
	}
}

// sendChunk frames one request chunk, enforcing the per-stream byte cap while
// reading rather than after buffering.
func (s *TunnelStream) sendChunk(chunk []byte) bool {
	if s.max() > 0 && s.sent.Add(int64(len(chunk))) > s.max() {
		s.failLocal(tunnelCodeBodyTooLarge, "tunnel request exceeds the stream limit", errTunnelStreamTooLarge)
		return false
	}
	s.touch()
	f, err := tunnel.BodyFrame(s.id, tunnel.PhaseRequest, chunk)
	if err != nil {
		s.failLocal(tunnelCodeFrame, "tunnel request frame is invalid", err)
		return false
	}
	return s.c.sendTracked(f) == nil
}

// endRequest closes the request side with END.
func (s *TunnelStream) endRequest() {
	s.touch()
	f, err := tunnel.EndFrame(s.id, tunnel.PhaseRequest)
	if err != nil {
		s.failLocal(tunnelCodeFrame, "tunnel END frame is invalid", err)
		return
	}
	_ = s.c.sendTracked(f)
}

// max is the per-stream byte cap; zero disables it.
func (s *TunnelStream) max() int64 { return s.c.hub.maxBytes }

// touch postpones the idle deadline.
func (s *TunnelStream) touch() {
	if s.idle != nil {
		s.idle.touch()
	}
}

// deliverResponse records the one RESPONSE frame and wakes AwaitResponse.
func (s *TunnelStream) deliverResponse(meta tunnel.ResponseMeta) {
	s.mu.Lock()
	if s.finished || s.resp != nil {
		s.mu.Unlock()
		return
	}
	m := meta
	s.resp = &m
	close(s.respReady)
	s.mu.Unlock()
	s.touch()
}

// hasResponse reports whether the RESPONSE metadata has been recorded.
func (s *TunnelStream) hasResponse() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resp != nil
}

// responseMeta returns the recorded RESPONSE metadata.
func (s *TunnelStream) responseMeta() tunnel.ResponseMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resp == nil {
		return tunnel.ResponseMeta{}
	}
	return *s.resp
}

// terminalError returns the stream's terminal cause, or the closed sentinel.
func (s *TunnelStream) terminalError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal != nil {
		return s.terminal
	}
	return errTunnelClosed
}

// AwaitResponse waits for the agent's RESPONSE metadata. A stream that ended
// first returns its terminal error instead of a zero ResponseMeta.
func (s *TunnelStream) AwaitResponse() (tunnel.ResponseMeta, error) {
	select {
	case <-s.respReady:
		return s.responseMeta(), nil
	case <-s.done:
		if s.hasResponse() {
			return s.responseMeta(), nil
		}
		return tunnel.ResponseMeta{}, s.terminalError()
	}
}

// Body returns the response body reader. Closing it retires the stream, which
// is what cancels an abandoned download or log tail.
func (s *TunnelStream) Body() io.ReadCloser { return &tunnelBodyReader{st: s} }

// pushResponse feeds one response chunk into the body pipe. The write blocks
// while the caller is not reading: that is backpressure to the agent.
func (s *TunnelStream) pushResponse(chunk []byte) error {
	if s.max() > 0 && s.received.Add(int64(len(chunk))) > s.max() {
		return errTunnelStreamTooLarge
	}
	s.touch()
	_, err := s.bodyW.Write(chunk)
	return err
}

// endResponse finishes a stream whose response body was fully delivered.
func (s *TunnelStream) endResponse() { s.finish(nil) }

// failPeer finishes the stream with an error the agent reported, or with the
// connection failure; no frame goes back.
func (s *TunnelStream) failPeer(err error) { s.finish(err) }

// failLocal finishes the stream and tells the agent why, then remembers the id
// as dead until the peer's own terminal frame arrives.
func (s *TunnelStream) failLocal(code, msg string, cause error) {
	if s.isFinished() {
		return
	}
	s.c.markDead(s.id)
	if f, err := tunnel.ErrorFrame(s.id, tunnel.ErrorMeta{Code: code, Message: tunnelMessage(msg)}); err == nil {
		_ = s.c.sendTracked(f)
	}
	s.finish(&tunnelError{code: code, err: cause})
}

// closeLocal abandons the stream from this side: CANCEL goes out and the
// caller's waiter unblocks with err.
func (s *TunnelStream) closeLocal(err error) {
	if s.isFinished() {
		return
	}
	s.c.markDead(s.id)
	if f, err := tunnel.CancelFrame(s.id); err == nil {
		_ = s.c.sendTracked(f)
	}
	s.finish(err)
}

// Close retires the stream. A stream that already ended normally sends nothing;
// an abandoned one sends CANCEL so the agent stops working on it.
func (s *TunnelStream) Close() {
	if !s.isFinished() {
		s.closeLocal(errTunnelClosed)
	}
	_ = s.bodyR.Close()
}

// isFinished reports whether the stream reached a terminal state.
func (s *TunnelStream) isFinished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished
}

// finish is the one terminal transition: stop the clocks, record the cause,
// unblock every waiter and release the connection slot.
func (s *TunnelStream) finish(err error) {
	s.finishOnce.Do(func() {
		s.idle.stop()
		s.total.stop()
		s.mu.Lock()
		s.finished = true
		s.terminal = err
		s.mu.Unlock()
		close(s.done)
		if err != nil {
			_ = s.bodyW.CloseWithError(err)
		} else {
			_ = s.bodyW.Close()
		}
		s.c.forget(s)
	})
}
