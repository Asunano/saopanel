package nodehub

// The outbound half of one tunnel connection: the single writer, control
// frames and the WebSocket-message reader the Decoder consumes.

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

// send queues one outbound frame. The writer pump is the only socket writer.
func (c *tunnelConn) send(f tunnel.Frame) error {
	select {
	case c.out <- f:
		return nil
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

// writePump is the socket's only writer. A frame is one binary message.
func (c *tunnelConn) writePump(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-c.out:
			if err := c.writeFrame(f); err != nil {
				c.hub.log.Debug("agent tunnel write failed", "node", c.nodeID, "err", err)
				c.conn.Close() // the reader sees it and ends the session
				return
			}
		}
	}
}

// writeFrame writes exactly one tunnel frame as one WebSocket message.
func (c *tunnelConn) writeFrame(f tunnel.Frame) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
	w, err := c.conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return err
	}
	if err := tunnel.NewEncoder(w).WriteFrame(f); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// pingLoop keeps the agent's read deadline and any NAT mapping alive.
func (c *tunnelConn) pingLoop(ctx context.Context) {
	t := time.NewTicker(c.hub.ping)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(tunnelWriteTimeout)); err != nil {
				c.hub.log.Debug("agent tunnel ping failed", "node", c.nodeID, "err", err)
				c.conn.Close()
				return
			}
		}
	}
}

// tunnelMessageReader concatenates WebSocket data messages into the byte stream
// the tunnel Decoder expects, so a frame may span or share messages.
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
