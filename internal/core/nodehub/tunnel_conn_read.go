package nodehub

// The inbound half of one tunnel connection: what the agent is allowed to send
// and how a frame becomes bytes on a stream. Kept apart from tunnel_conn.go so
// each file stays inside the structure budget.

import (
	"errors"
	"fmt"
	"io"
	"time"

	"saopanel/internal/tunnel"
)

// dispatch validates one inbound frame and routes it. An inconsistent frame ends
// the connection: continuing would attribute bytes to the wrong stream.
func (c *tunnelConn) dispatch(f tunnel.Frame) error {
	if c.deadFrame(f) {
		return nil
	}
	if err := c.checkPhase(f); err != nil {
		return err
	}
	if err := c.tracker.Observe(f); err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	switch f.Type {
	case tunnel.TypeResponse:
		return c.deliverResponse(f)
	case tunnel.TypeBody:
		return c.deliverBody(f)
	case tunnel.TypeEnd:
		return c.deliverEnd(f)
	case tunnel.TypeError:
		return c.failStream(f)
	case tunnel.TypeCancel:
		c.cancelStream(f.StreamID)
		return nil
	default:
		// REQUEST is panel-to-agent only; the agent cannot open a stream.
		return fmt.Errorf("tunnel: protocol: agent sent %s", f.Type)
	}
}

// checkPhase keeps the agent on the response side of a stream: a BODY or END
// flagged as a request body would otherwise be accounted against the panel's
// own upload.
func (c *tunnelConn) checkPhase(f tunnel.Frame) error {
	if f.Type != tunnel.TypeBody && f.Type != tunnel.TypeEnd {
		return nil
	}
	phase, err := f.BodyPhase()
	if err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	if phase != tunnel.PhaseResponse {
		return fmt.Errorf("tunnel: protocol: agent sent %s %s body", f.Type, phase)
	}
	return nil
}

// deliverResponse hands the one RESPONSE metadata frame to its waiting caller.
func (c *tunnelConn) deliverResponse(f tunnel.Frame) error {
	st := c.stream(f.StreamID)
	if st == nil {
		return fmt.Errorf("tunnel: protocol: RESPONSE for unknown stream %s", f.StreamID)
	}
	meta, err := f.ParseResponse()
	if err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	st.deliverResponse(meta)
	return nil
}

// deliverBody feeds one response chunk to the caller. A stream that closed its
// body while the frame was in flight is not a protocol error: the chunk is
// dropped and the stream is left dead until its terminal frame arrives.
func (c *tunnelConn) deliverBody(f tunnel.Frame) error {
	st := c.stream(f.StreamID)
	if st == nil {
		return nil
	}
	switch err := st.pushResponse(f.Payload); {
	case err == nil:
		return nil
	case errors.Is(err, io.ErrClosedPipe), errors.Is(err, io.ErrUnexpectedEOF):
		return nil
	case errors.Is(err, errTunnelStreamTooLarge):
		st.failLocal(tunnelCodeBodyTooLarge, "tunnel response exceeds the stream limit", errTunnelStreamTooLarge)
		return nil
	default:
		return err
	}
}

// deliverEnd closes the response body of a finished stream.
func (c *tunnelConn) deliverEnd(f tunnel.Frame) error {
	if st := c.stream(f.StreamID); st != nil {
		st.endResponse()
	}
	return nil
}

// failStream applies the agent's terminal ERROR frame.
func (c *tunnelConn) failStream(f tunnel.Frame) error {
	st := c.stream(f.StreamID)
	if st == nil {
		return nil
	}
	meta, err := f.ParseError()
	if err != nil {
		return fmt.Errorf("tunnel: protocol: %w", err)
	}
	st.failPeer(&tunnelError{code: meta.Code, err: errors.New(meta.Message)})
	return nil
}

// cancelStream stops a stream the agent abandoned. CANCEL is idempotent, so a
// missing stream is not an error.
func (c *tunnelConn) cancelStream(id tunnel.StreamID) {
	if st := c.stream(id); st != nil {
		st.failPeer(&tunnelError{code: tunnelCodeCanceled, err: errTunnelPeerCanceled})
	}
}

// markDead records a locally terminated stream for the read loop.
func (c *tunnelConn) markDead(id tunnel.StreamID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.dead) >= tunnelDeadLimit {
		for old := range c.dead {
			c.tracker.Forget(old)
		}
		c.dead = make(map[tunnel.StreamID]time.Time)
	}
	c.dead[id] = time.Now()
}

// deadFrame consumes frames for a stream the panel already ended. A terminal
// frame retires the id; body frames are dropped. A REQUEST naming a dead id is
// left to StreamTracker, which either rejects it as a duplicate or treats it as
// a fresh stream once the old state is gone.
func (c *tunnelConn) deadFrame(f tunnel.Frame) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.dead[f.StreamID]; !ok {
		return false
	}
	switch f.Type {
	case tunnel.TypeRequest:
		delete(c.dead, f.StreamID)
		return false
	case tunnel.TypeEnd, tunnel.TypeCancel, tunnel.TypeError:
		delete(c.dead, f.StreamID)
		c.tracker.Forget(f.StreamID)
	}
	return true
}
