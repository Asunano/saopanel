package agentcore

// P4a-7 follow: GET /v1/containers/{id}/logs/stream?tail=&timestamps=&follow=&since=
//
// The one long-lived Docker response. It shares the read route's gates (the
// docker backend must exist, the container reference must normalize, the
// daemon must answer) and then writes one SSE frame per demultiplexed line.
// The reader in dockerctl never buffers the daemon response, so a following
// container costs one 32 KiB chunk plus two bounded line buffers.
//
// The panel proxies this route without buffering (internal/api); the panel's
// admin/enabled/allowlist policy runs there because the agent has no session
// and no panel configuration. The agent still validates everything it sends to
// the daemon: the closed action word, the reference, the two booleans and the
// optional resume cursor.
//
// Idle streams get a `: keepalive` comment frame every 15s. A reverse proxy
// commonly closes a response that has produced no bytes for 30-60s; the
// comment is ignored by every SSE parser but keeps the connection warm. The
// reader runs on its own goroutine so a container that stays silent can still
// be kept alive; the stream's Close unblocks that read when the handler leaves.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// apiPathContainersLogsStream is the follow endpoint. The JSON read stays
	// at /logs; a separate path lets the route manifest advertise SSE as this
	// operation's media instead of a conditional content type.
	apiPathContainersLogsStream = "/v1/containers/{id}/logs/stream"

	dockerLogFrameMax = 64 << 10
	// dockerLogKeepAlive is the documented 15s SSE heartbeat.
	dockerLogKeepAlive = 15 * time.Second
	// dockerLogCursorMax bounds a client cursor before it reaches Docker.
	dockerLogCursorMax = 64
)

var dockerLogKeepAliveFrame = []byte(": keepalive\n\n")

// dockerLogStream is the subset of *dockerctl.LogStream the handler needs.
// Keeping it an interface lets the HTTP tests drive the pump with a fake
// without a Docker daemon.
type dockerLogStream interface {
	Next() (dockerctl.LogLine, error)
	Close() error
}

// dockerLogStreamer is the optional Docker backend capability. A backend that
// cannot follow answers docker_unsupported instead of silently falling back to
// a buffered read. since is a daemon timestamp (RFC3339Nano) or Unix seconds;
// an empty value starts a fresh stream.
type dockerLogStreamer interface {
	LogsStream(context.Context, string, int, bool, bool, string) (dockerLogStream, error)
}

type dockerLogFrame struct {
	Stream    string `json:"stream"`
	Line      string `json:"line"`
	Truncated bool   `json:"truncated,omitempty"`
	// Ts is the daemon's timestamp for this line when timestamps=1. It is the
	// cursor a client sends back as ?since= after a pause or a disconnect.
	Ts string `json:"ts,omitempty"`
}

type dockerLogEnd struct {
	Reason string `json:"reason"`
}

type dockerLogError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// handleDockerLogsStream answers the follow route. Everything that can fail
// with a JSON envelope is settled before the 200; after that the only signal
// is an SSE event and a close.
func (s *APIServer) handleDockerLogsStream(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET opens a log stream", rid)
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	streamer, ok := mgr.(dockerLogStreamer)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, "docker_unsupported",
			"当前 Docker 后端不支持实时日志", rid)
		return
	}
	tail, timestamps, follow, since, ok := s.dockerLogArgs(w, r, rid)
	if !ok {
		return
	}
	stream, err := streamer.LogsStream(r.Context(), id, tail, timestamps, follow, since)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	defer func() { _ = stream.Close() }()
	rc := http.NewResponseController(w)
	if _, ok := w.(http.Flusher); !ok {
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable",
			"streaming is not supported by this connection", rid)
		return
	}
	// A quiet container must not hit the server's 30s write deadline: the
	// stream is long-lived, so the per-write budget is cleared here and the
	// heartbeat below keeps reverse proxies from treating the silence as a
	// dead connection.
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}
	s.pumpDockerLogs(w, rc, r.Context(), stream, rid, timestamps)
}

// dockerLogArgs parses tail, timestamps, follow and since. An absent follow is
// true: the endpoint exists to follow, and a caller that wants one snapshot
// uses the JSON read route. tail=0 is the "no history, live only" case; a since
// cursor replays the daemon's history from that timestamp instead.
func (s *APIServer) dockerLogArgs(w http.ResponseWriter, r *http.Request, rid string) (
	tail int, timestamps, follow bool, since string, ok bool) {
	q := r.URL.Query()
	tail, err := dockerctl.NormalizeStreamTail(q.Get("tail"))
	if err != nil {
		writeDockerError(w, rid, err)
		return 0, false, false, "", false
	}
	timestamps, ok = dockerBoolArg(w, rid, q.Get("timestamps"))
	if !ok {
		return 0, false, false, "", false
	}
	follow = true
	if raw, present := q["follow"]; present {
		if follow, ok = dockerBoolArg(w, rid, raw[0]); !ok {
			return 0, false, false, "", false
		}
	}
	if since, ok = dockerLogSinceArg(w, rid, q.Get("since")); !ok {
		return 0, false, false, "", false
	}
	return tail, timestamps, follow, since, true
}

// dockerLogSinceArg validates the resume cursor before it can reach the
// daemon. Docker accepts RFC3339Nano and Unix timestamps; the stream only
// forwards those two closed forms, never a relative duration or free text.
func dockerLogSinceArg(w http.ResponseWriter, rid, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	if len(raw) <= dockerLogCursorMax && dockerLogCursor(raw) {
		return raw, true
	}
	writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
		"since 必须是 RFC3339Nano 时间或 Unix 时间戳"))
	return "", false
}

func dockerLogCursor(raw string) bool {
	if _, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	return err == nil && n >= 0
}

// pumpDockerLogs writes one frame per line until the container exits, the
// caller disconnects or the daemon fails. The blocking daemon read runs on
// another goroutine so a silent container still receives the heartbeat; the
// reader's only side effect is a value on a channel, and every write stays on
// this goroutine.
func (s *APIServer) pumpDockerLogs(w http.ResponseWriter, rc *http.ResponseController,
	ctx context.Context, stream dockerLogStream, rid string, timestamps bool) {
	events := make(chan dockerLogRead)
	stop := make(chan struct{})
	defer close(stop)
	rt.Go("docker-log-stream-read", func(context.Context) {
		readDockerLogs(stream, events, stop)
	})
	ping := time.NewTicker(s.dockerLogPingInterval())
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if writeDockerLogFrame(w, rc, dockerLogKeepAliveFrame) != nil {
				return
			}
		case event := <-events:
			if event.err != nil {
				s.endDockerLogStream(w, rc, ctx, rid, event.err)
				return
			}
			if ctx.Err() != nil {
				return
			}
			payload, ok := encodeDockerLogFrame(event.line, timestamps)
			if !ok {
				return
			}
			if writeDockerLogEvent(w, rc, "log", payload) != nil {
				return
			}
		}
	}
}

// dockerLogRead is one item from the daemon reader. Exactly one of line/err is
// meaningful; err != nil ends the stream.
type dockerLogRead struct {
	line dockerctl.LogLine
	err  error
}

// readDockerLogs turns the blocking Next loop into channel events. It stops
// when the handler closes stop; a blocked Next itself is released by the
// handler's deferred stream.Close.
func readDockerLogs(stream dockerLogStream, out chan<- dockerLogRead, stop <-chan struct{}) {
	for {
		line, err := stream.Next()
		select {
		case out <- dockerLogRead{line: line, err: err}:
		case <-stop:
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *APIServer) dockerLogPingInterval() time.Duration {
	if s.dockerLogPing > 0 {
		return s.dockerLogPing
	}
	return dockerLogKeepAlive
}

// encodeDockerLogFrame marshals one line and records the daemon timestamp as
// the resume cursor. Only a line requested with timestamps=1 carries a
// parseable RFC3339Nano prefix; a container's own text is never reinterpreted
// as one.
func encodeDockerLogFrame(line dockerctl.LogLine, timestamps bool) ([]byte, bool) {
	ts := ""
	if timestamps {
		ts = dockerLogTimestamp(line.Text)
	}
	payload, err := json.Marshal(dockerLogFrame{
		Stream: line.Stream, Line: line.Text, Truncated: line.Truncated, Ts: ts,
	})
	if err != nil || len(payload) > dockerLogFrameMax {
		return nil, false
	}
	return payload, true
}

// dockerLogTimestamp returns the RFC3339Nano prefix Docker adds when
// timestamps=1. An unparseable prefix is left alone (no cursor), so a line
// that merely starts with a timestamp-shaped word still renders normally.
func dockerLogTimestamp(text string) string {
	cut := strings.IndexByte(text, ' ')
	if cut <= 0 || cut > dockerLogCursorMax {
		return ""
	}
	ts := text[:cut]
	if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
		return ""
	}
	return ts
}

// endDockerLogStream reports a clean exit as `end` and a failure as `error`.
// A disconnect writes nothing: the socket is already gone.
func (s *APIServer) endDockerLogStream(w http.ResponseWriter, rc *http.ResponseController,
	ctx context.Context, rid string, err error) {
	if ctx.Err() != nil {
		return
	}
	if errors.Is(err, io.EOF) {
		payload, _ := json.Marshal(dockerLogEnd{Reason: "container_exit"})
		_ = writeDockerLogEvent(w, rc, "end", payload)
		return
	}
	code := dockerctl.CodeOf(err)
	if code == "" {
		code = "docker_error"
	}
	payload, _ := json.Marshal(dockerLogError{Code: code, Message: err.Error()})
	_ = writeDockerLogEvent(w, rc, "error", payload)
	s.log.Debug("docker log stream ended", "request_id", rid, "code", code)
}

// writeDockerLogEvent writes and flushes one SSE event frame. The payload is
// already bounded by the line cap; truncating a longer JSON would produce an
// invalid frame, so callers check the size before calling.
func writeDockerLogEvent(w http.ResponseWriter, rc *http.ResponseController,
	event string, payload []byte) error {
	var b strings.Builder
	b.Grow(len(payload) + len(event) + 16)
	b.WriteString("event: ")
	b.WriteString(event)
	b.WriteString("\ndata: ")
	b.Write(payload)
	b.WriteString("\n\n")
	return writeDockerLogFrame(w, rc, []byte(b.String()))
}

// writeDockerLogFrame writes one raw frame (an event or the keepalive comment)
// and flushes it.
func writeDockerLogFrame(w http.ResponseWriter, rc *http.ResponseController, frame []byte) error {
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return rc.Flush()
}
