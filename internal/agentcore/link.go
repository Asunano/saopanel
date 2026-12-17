package agentcore

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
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
//
// The third value is the one-time nct_ the panel issued when this handshake
// spent an enrollment token; it is empty on every other path. The caller
// persists it before the next reconnect. Tiny is the panel-selected memory
// profile (false when an old panel omits the field). MirrorMode is the
// panel-selected GitHub download mode (empty when an old panel omits it, which
// the agent normalizes to auto).
func (a *Agent) handshake(conn *websocket.Conn) (time.Duration, time.Duration, string, bool, string, error) {
	hello := protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
		Protocol:     protocol.Version,
		NodeID:       a.id,
		Name:         a.name,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		AgentVersion: a.opts.Version,
		StartedAt:    time.Now().Unix(),
		// The BFF needs the machine's own name and the address of the loopback
		// HTTP API before it can call it. Both are additive fields: an old
		// panel ignores them, a new one stops shelling out to `hostname`.
		Hostname: a.name,
		APIAddr:  a.APIAddr(),
	}}
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if err := conn.WriteJSON(hello); err != nil {
		return 0, 0, "", false, "", fmt.Errorf("hello: %w", err)
	}

	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		return 0, 0, "", false, "", fmt.Errorf("welcome: %w", err)
	}
	if frame.Type != protocol.TypeWelcome || frame.Welcome == nil {
		return 0, 0, "", false, "", fmt.Errorf("handshake: expected welcome, got %q", frame.Type)
	}

	heartbeat := a.opts.Heartbeat
	if frame.Welcome.HeartbeatSec > 0 {
		heartbeat = time.Duration(frame.Welcome.HeartbeatSec) * time.Second
	}
	sampleEvery := a.opts.SampleEvery
	if frame.Welcome.SampleSec > 0 {
		sampleEvery = time.Duration(frame.Welcome.SampleSec) * time.Second
	}
	return heartbeat, sampleEvery, strings.TrimSpace(frame.Welcome.Credential),
		frame.Welcome.Tiny, strings.TrimSpace(frame.Welcome.MirrorMode), nil
}

// adoptCredential switches the next dial to the nct_ the panel just issued and
// persists it for a restart. It deliberately never aborts the live session: an
// unwritable token file costs the credential on restart, not the link now.
func (a *Agent) adoptCredential(credential string) {
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return
	}
	a.opts.Token = credential
	if a.opts.TokenFile == "" {
		a.log.Warn("panel issued a node credential but no token file is configured")
		return
	}
	if err := writeCredentialFile(a.opts.TokenFile, credential); err != nil {
		a.log.Warn("cannot persist node credential", "path", a.opts.TokenFile, "err", err)
		return
	}
	a.log.Info("persisted node credential", "path", a.opts.TokenFile)
}

// writeCredentialFile replaces path with token atomically at 0600, creating its
// parent 0700 first. A half-written bearer would make every reconnect fail, so
// the new bytes are fsynced under a temp name and renamed into place.
func writeCredentialFile(path, token string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credential-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(token + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// watchClose closes conn when the agent shuts down so a blocked reader wakes.
func (a *Agent) watchClose(ctx context.Context, conn *websocket.Conn, done <-chan struct{}) {
	rt.Go("agent.closewatch", func(context.Context) {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	})
}
