package agentcore

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// connect dials the panel. The token never rides in the URL: it would land in
// proxy access logs, in `ps` output of a reverse proxy and in shell history.
func (a *Agent) connect(ctx context.Context) (*websocket.Conn, error) {
	hdr := http.Header{}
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
			return nil, fmt.Errorf("dial: %w (http %d)", err, resp.StatusCode)
		}
		return nil, fmt.Errorf("dial: %w", err)
	}
	return conn, nil
}

// defaultDial is the production WebSocket dialer. Keeping it out of New keeps
// the constructor under the structure linter's function budget.
func defaultDial() DialFunc {
	d := &websocket.Dialer{
		HandshakeTimeout: dialTimeout,
		Proxy:            http.ProxyFromEnvironment,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
	}
	return func(ctx context.Context, url string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
		return d.DialContext(ctx, url, hdr)
	}
}

// handshake sends Hello and reads Welcome. The panel owns both cadences: a tiny
// panel asks for one metric sample a minute, while liveness stays on the
// heartbeat, so a missed sample never marks the node offline.
func (a *Agent) handshake(conn *websocket.Conn) (time.Duration, time.Duration, error) {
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
		return 0, 0, fmt.Errorf("hello: %w", err)
	}

	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		return 0, 0, fmt.Errorf("welcome: %w", err)
	}
	if frame.Type != protocol.TypeWelcome || frame.Welcome == nil {
		return 0, 0, fmt.Errorf("handshake: expected welcome, got %q", frame.Type)
	}

	heartbeat := a.opts.Heartbeat
	if frame.Welcome.HeartbeatSec > 0 {
		heartbeat = time.Duration(frame.Welcome.HeartbeatSec) * time.Second
	}
	sampleEvery := a.opts.SampleEvery
	if frame.Welcome.SampleSec > 0 {
		sampleEvery = time.Duration(frame.Welcome.SampleSec) * time.Second
	}
	return heartbeat, sampleEvery, nil
}
