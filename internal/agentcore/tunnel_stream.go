package agentcore

// One tunnel stream: the request body pipe the panel writes into, the deadline
// and size budgets of the stream, and the terminal-frame state machine. The
// session owns the registry; exactly one proxy handler goroutine owns a stream
// and sends its RESPONSE/BODY/END frames, while the session's read loop feeds
// request body frames in. The mutex below is only for that hand-off.

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/tunnel"
)

var (
	// errTunnelPeerCanceled means the panel sent CANCEL or ERROR; the handler
	// must stop without answering, because the peer already finished the
	// stream and a late frame would be a protocol violation there.
	errTunnelPeerCanceled = errors.New("tunnel: canceled by panel")
	errTunnelIdleTimeout  = errors.New("tunnel: stream idle timeout")
	errTunnelTotalTimeout = errors.New("tunnel: stream total timeout")
	// errTunnelAborted means the local side gave up on the stream.
	errTunnelAborted = errors.New("tunnel: stream aborted")
	// errTunnelStreamTooLarge is the per-stream byte cap in either direction.
	errTunnelStreamTooLarge = errors.New("tunnel: stream byte limit exceeded")
)

// tunnelStream is one multiplexed request. A request body is an io.Pipe: the
// panel's BODY frames are written into it and END closes it, so the loopback
// request body streams instead of buffering a multi-gigabyte upload.
type tunnelStream struct {
	s    *tunnelSession
	id   tunnel.StreamID
	meta tunnel.RequestMeta

	ctx    context.Context
	cancel context.CancelCauseFunc

	bodyR     *io.PipeReader
	bodyW     *io.PipeWriter
	writeOnce sync.Once
	idle      *tunnelIdleTimer
	total     *time.Timer
	max       int64

	requestEnded atomic.Bool
	received     atomic.Int64

	mu        sync.Mutex
	canceled  bool // peer CANCEL/ERROR, local abort or handler exit
	responded bool
	failed    bool
	finished  bool
}

// newTunnelStream builds the stream and starts its idle and total clocks. The
// request body arrives after the REQUEST frame, so the idle clock starts here.
// The idle window is the REQUEST's override when it carries one (a long export
// or restore names the call's own budget), otherwise the connection default.
func newTunnelStream(s *tunnelSession, id tunnel.StreamID, meta tunnel.RequestMeta) *tunnelStream {
	ctx, cancel := context.WithCancelCause(s.ctx)
	st := &tunnelStream{
		s:      s,
		id:     id,
		meta:   meta,
		ctx:    ctx,
		cancel: cancel,
		max:    s.c.opts.MaxStreamBytes,
	}
	st.bodyR, st.bodyW = io.Pipe()
	if total := s.c.opts.TotalTimeout; total > 0 {
		st.total = time.AfterFunc(total, func() { cancel(errTunnelTotalTimeout) })
	}
	st.idle = newTunnelIdleTimer(tunnel.IdleWindow(s.c.opts.IdleTimeout, meta.IdleTimeoutMS),
		func() { cancel(errTunnelIdleTimeout) })
	return st
}

// touch records activity, which postpones the idle deadline.
func (st *tunnelStream) touch() { st.idle.touch() }

// push hands one request BODY chunk to the loopback request body. It blocks
// while the API is not reading: that is flow control toward the panel.
func (st *tunnelStream) push(chunk []byte) error {
	if st.max > 0 && st.received.Add(int64(len(chunk))) > st.max {
		return errTunnelStreamTooLarge
	}
	st.touch()
	_, err := st.bodyW.Write(chunk)
	return err
}

// endRequest closes the request body after the panel's END.
func (st *tunnelStream) endRequest() {
	st.requestEnded.Store(true)
	st.writeOnce.Do(func() { st.bodyW.Close() })
}

// cancelByPeer stops the handler after the panel gave up on the stream.
func (st *tunnelStream) cancelByPeer() {
	st.mu.Lock()
	st.canceled = true
	st.mu.Unlock()
	st.cancel(errTunnelPeerCanceled)
}

// abort terminates the stream locally and reports why. The ERROR goes out
// before the cancellation so a timeout and a failure never race into silence.
func (st *tunnelStream) abort(code, msg string) {
	st.fail(code, msg)
	st.mu.Lock()
	st.canceled = true
	st.mu.Unlock()
	st.cancel(errTunnelAborted)
}

// active reports whether another outbound frame is still allowed.
func (st *tunnelStream) active() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return !st.canceled && !st.failed && !st.finished
}

// fail sends the one terminal ERROR frame a stream may carry. A second call,
// or a call after the peer cancelled, is ignored.
func (st *tunnelStream) fail(code, msg string) {
	st.mu.Lock()
	if st.canceled || st.failed || st.finished {
		st.mu.Unlock()
		return
	}
	st.failed = true
	st.mu.Unlock()
	f, err := tunnel.ErrorFrame(st.id, tunnel.ErrorMeta{Code: code, Message: tunnelMessage(msg)})
	if err != nil {
		return
	}
	_ = st.s.send(f)
}

// response sends the single RESPONSE frame.
func (st *tunnelStream) response(status int, headers []tunnel.Header, bodyLen int64) bool {
	st.mu.Lock()
	if st.canceled || st.failed || st.finished || st.responded {
		st.mu.Unlock()
		return false
	}
	st.responded = true
	st.mu.Unlock()
	f, err := tunnel.ResponseFrame(st.id, tunnel.ResponseMeta{
		Status: status, Headers: headers, BodyLen: bodyLen,
	})
	if err != nil {
		st.fail("response_invalid", err.Error())
		return false
	}
	return st.s.send(f) == nil
}

// body sends one response BODY chunk. BodyFrame copies the chunk, so the
// caller's read buffer is reusable.
func (st *tunnelStream) body(chunk []byte) bool {
	if !st.active() {
		return false
	}
	st.touch()
	f, err := tunnel.BodyFrame(st.id, tunnel.PhaseResponse, chunk)
	if err != nil {
		st.fail("frame_invalid", err.Error())
		return false
	}
	return st.s.send(f) == nil
}

// endResponse sends the response END that closes the stream.
func (st *tunnelStream) endResponse() {
	st.mu.Lock()
	if st.canceled || st.failed || st.finished {
		st.mu.Unlock()
		return
	}
	st.finished = true
	st.mu.Unlock()
	f, err := tunnel.EndFrame(st.id, tunnel.PhaseResponse)
	if err != nil {
		return
	}
	_ = st.s.send(f)
}

// copyResponse streams the local API's response body into BODY frames and
// enforces the per-stream byte cap while reading, not after buffering.
func (st *tunnelStream) copyResponse(body io.Reader) error {
	buf := make([]byte, tunnelBodyChunk)
	var total int64
	for {
		n, err := body.Read(buf)
		if n > 0 {
			total += int64(n)
			if st.max > 0 && total > st.max {
				return errTunnelStreamTooLarge
			}
			if !st.body(buf[:n]) {
				return errTunnelAborted
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// failStream maps an I/O failure to the tunnel error code the panel sees.
func (st *tunnelStream) failStream(err error) {
	if errors.Is(err, errTunnelStreamTooLarge) {
		st.fail("body_too_large", "agent response exceeds the tunnel stream limit")
		return
	}
	st.fail(tunnelFailureCode(st.ctx, err), tunnelErrorMessage(err))
}

// close releases the stream's clocks and both pipe ends. Safe to call once
// from the session after the handler returned.
func (st *tunnelStream) close() {
	st.idle.stop()
	if st.total != nil {
		st.total.Stop()
	}
	st.mu.Lock()
	st.canceled = true
	st.mu.Unlock()
	st.cancel(errTunnelAborted)
	st.writeOnce.Do(func() { st.bodyW.Close() })
	st.bodyR.Close()
}

// tunnelIdleTimer postpones a cancellation while the stream is active. Reset
// is serialized because the reader loop and the response writer both touch it.
type tunnelIdleTimer struct {
	mu      sync.Mutex
	d       time.Duration
	timer   *time.Timer
	stopped bool
}

func newTunnelIdleTimer(d time.Duration, fire func()) *tunnelIdleTimer {
	it := &tunnelIdleTimer{d: d}
	if d > 0 {
		it.timer = time.AfterFunc(d, fire)
	}
	return it
}

func (it *tunnelIdleTimer) touch() {
	it.mu.Lock()
	defer it.mu.Unlock()
	if it.timer != nil && !it.stopped {
		it.timer.Reset(it.d)
	}
}

func (it *tunnelIdleTimer) stop() {
	it.mu.Lock()
	defer it.mu.Unlock()
	it.stopped = true
	if it.timer != nil {
		it.timer.Stop()
	}
}

// tunnelMessage keeps an ERROR diagnostic inside the metadata bound without
// ever carrying a credential (callers pass I/O text, not headers).
func tunnelMessage(msg string) string {
	if len(msg) > tunnel.MaxErrorMessageBytes {
		return msg[:tunnel.MaxErrorMessageBytes]
	}
	return msg
}
