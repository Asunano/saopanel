package agentcore

// Streaming tail of one registered log source: GET /v1/logs/tail/stream.
//
// This is the only long-lived response on the agent API. It stays read-only and
// source-id based (the caller names a registered source and a byte offset,
// never a path), and it reuses the tail reader in files_tail.go: the first
// frame is the same bounded 200-line window as /v1/logs/tail, and every later
// frame is only the text appended since the previous poll.
//
// A fresh connection starts at offset=0 and gets the tail; a reconnecting client
// sends the last id it saw, which is a byte offset, and gets only what it
// missed. One poll per second, one comment frame every 15s, and no buffering:
// the handler writes and flushes one frame at a time.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"saopanel/internal/core/policy"
)

const (
	apiPathLogsTailStream = "/v1/logs/tail/stream"

	// logStreamInterval is the poll cadence. A log viewer that lags by a second
	// costs one stat/read per file per second, not a watch per file.
	logStreamInterval = time.Second
	// logStreamPing keeps a reverse proxy from closing an idle stream.
	logStreamPing = 15 * time.Second
	// logStreamLineMax truncates one line. A log line is unbounded on disk; a
	// frame is not, and the first 2 KiB of a line are the useful part.
	logStreamLineMax = 2 << 10
	// logStreamMaxFrame is the hard ceiling for one frame. The raw-text budget
	// keeps a normal frame well below it; a batch whose JSON escapes past this
	// is split, so the ceiling holds for any content.
	logStreamMaxFrame = 64 << 10
)

var (
	logStreamPingFrame = []byte(": ping\n\n")
	errLogOffset       = errors.New("log stream offset is not a non-negative integer")
)

// handleLogTailStream answers GET /v1/logs/tail/stream?source=&offset=.
//
// Everything that can fail with a JSON answer (unwired policy, unknown source,
// bad offset, unreadable source) is settled before the 200: once the header is
// out, the only way to report a problem is to close the stream, and the client
// reconnects with its offset.
func (s *APIServer) handleLogTailStream(w http.ResponseWriter, r *http.Request, rid string) {
	// requireGET lets HEAD through for the JSON endpoints. Here it would hold
	// the connection until the write deadline for a body that is never sent.
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET opens a stream", rid)
		return
	}
	if !s.logsAPIWired(w, rid) {
		return
	}
	src, ok := s.pickLogSource(w, r, rid)
	if !ok {
		return
	}
	offset, err := logStreamOffset(r)
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid",
			"offset must be a non-negative byte offset", rid)
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		// Only an intermediary that wraps the writer can reach this; the
		// standard net/http writer always flushes. Fail before the 200 so the
		// client gets the documented code instead of an empty stream.
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable",
			"streaming is not supported by this connection", rid)
		return
	}
	f, path, err := s.openLogSource(src)
	if err != nil {
		writeLogReadError(w, err, rid)
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		_ = f.Close()
		return
	}
	s.streamLogSource(r.Context(), w, rc, src, f, path, offset, rid)
}

// openLogSource opens a registered source through the policy and keeps the
// descriptor. It mirrors readLogTail's gates: the policy decides, and a leaf
// that is not a regular file is refused before it can block the handler.
func (s *APIServer) openLogSource(src logSource) (*os.File, string, error) {
	d := s.pol.Decide(src.path, policy.ModeRead)
	if !d.Allowed {
		return nil, "", &policy.DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
	}
	info, err := os.Lstat(d.Path)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() {
		return nil, "", errLogSourceNotFile
	}
	f, err := s.pol.Open(src.path, policy.ModeRead)
	if err != nil {
		return nil, "", err
	}
	return f, d.Path, nil
}

// streamLogSource owns the open descriptor and the two tickers until the client
// goes away. f is reassigned on rotation, and the deferred closure closes
// whichever descriptor is current, so a rotation cannot leak the old one.
func (s *APIServer) streamLogSource(ctx context.Context, w http.ResponseWriter, rc *http.ResponseController,
	src logSource, f *os.File, path string, offset int64, rid string) {
	defer func() { _ = f.Close() }()

	if offset <= 0 || logFileShrank(f, offset) {
		var ok bool
		if offset, ok = s.tailInto(w, rc, f, rid); !ok {
			return
		}
	}
	poll := time.NewTicker(logStreamInterval)
	defer poll.Stop()
	ping := time.NewTicker(logStreamPing)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if err := writeLogFrame(w, rc, logStreamPingFrame); err != nil {
				return
			}
		case <-poll.C:
			if logSourceRotated(f, path, offset) {
				next, nextPath, nextOffset, ok := s.rotateLogStream(w, rc, src, f, rid)
				if !ok {
					return
				}
				f, path, offset = next, nextPath, nextOffset
				continue
			}
			lines, next, err := readFrom(f, offset)
			if err != nil {
				s.log.Debug("log stream read failed", "request_id", rid, "err", err)
				return
			}
			if len(lines) == 0 {
				continue
			}
			offset = next
			if err := writeLogLines(w, rc, offset, lines); err != nil {
				return
			}
		}
	}
}

// tailInto publishes the last 200 lines and returns the offset they end at.
func (s *APIServer) tailInto(w http.ResponseWriter, rc *http.ResponseController, f *os.File, rid string) (int64, bool) {
	lines, size, err := tailFile(f, logTailDefaultLines)
	if err != nil {
		s.log.Debug("log stream tail failed", "request_id", rid, "err", err)
		return 0, false
	}
	if err := writeLogLines(w, rc, size, lines); err != nil {
		return 0, false
	}
	return size, true
}

// rotateLogStream opens the source again after a rotation, republishes the last
// 200 lines of the new file and closes the old descriptor. ok is false when the
// source cannot be re-opened, which ends the stream so the client reconnects.
func (s *APIServer) rotateLogStream(w http.ResponseWriter, rc *http.ResponseController,
	src logSource, old *os.File, rid string) (*os.File, string, int64, bool) {
	f, path, err := s.openLogSource(src)
	if err != nil {
		s.log.Debug("log stream source unavailable", "request_id", rid, "err", err)
		return nil, "", 0, false
	}
	lines, size, err := tailFile(f, logTailDefaultLines)
	if err != nil {
		_ = f.Close()
		return nil, "", 0, false
	}
	if err := writeLogLines(w, rc, size, lines); err != nil {
		_ = f.Close()
		return nil, "", 0, false
	}
	_ = old.Close()
	return f, path, size, true
}

// logSourceRotated reports that the descriptor no longer describes the source
// path, or that the path shrank below the offset the client has. Comparing
// inodes matters for logrotate's rename-and-create: the old descriptor keeps
// growing, so its size alone would never say "rotated".
func logSourceRotated(f *os.File, path string, offset int64) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	cur, err := f.Stat()
	if err != nil || !os.SameFile(info, cur) {
		return true
	}
	return info.Size() < offset
}

// logFileShrank is the connect-time rotation check: the offset came from a
// previous connection and may predate a truncation.
func logFileShrank(f *os.File, offset int64) bool {
	info, err := f.Stat()
	return err != nil || info.Size() < offset
}

// logStreamOffset parses ?offset=. An absent value is 0 (tail this file), and
// anything that is not a non-negative integer is a 422 before the stream starts.
func logStreamOffset(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("offset"))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, errLogOffset
	}
	return n, nil
}

// logLinesFrame is the data payload of one `lines` event. Offset is the byte
// position the lines end at: the client sends it back as ?offset= after a
// disconnect, so it never sees a line twice or misses one.
type logLinesFrame struct {
	Offset int64    `json:"offset"`
	Lines  []string `json:"lines"`
}

// writeLogLines publishes the lines as one or more `lines` frames. Batching only
// happens when a poll (or the 200-line tail) carries more text than one frame
// may hold. A batch that JSON-escapes past logStreamMaxFrame is halved rather
// than written oversized, so a line of quotes or control bytes cannot produce an
// unbounded frame. Every frame of one poll shares the poll's end offset: the
// client reads them in order, and only a reconnect between frames would skip.
func writeLogLines(w http.ResponseWriter, rc *http.ResponseController, offset int64, lines []string) error {
	batches := logLineBatches(lines)
	for len(batches) > 0 {
		batch := batches[0]
		batches = batches[1:]
		frame, err := encodeLogLines(offset, batch)
		if err != nil {
			return err
		}
		if len(frame) > logStreamMaxFrame && len(batch) > 1 {
			half := len(batch) / 2
			batches = append([][]string{batch[:half], batch[half:]}, batches...)
			continue
		}
		if err := writeLogFrame(w, rc, frame); err != nil {
			return err
		}
	}
	return nil
}

// logLineBatches truncates every line and groups the result so one frame never
// carries more than logStreamChunk bytes of text. A poll that read nothing
// still produces one empty batch, because an empty file must still tell the
// client its offset.
func logLineBatches(lines []string) [][]string {
	batches := make([][]string, 0, 1)
	batch := make([]string, 0, len(lines))
	used := 0
	for _, line := range lines {
		line = truncateLogLine(line)
		if used > 0 && used+len(line)+1 > logStreamChunk {
			batches = append(batches, batch)
			batch = make([]string, 0, 1)
			used = 0
		}
		batch = append(batch, line)
		used += len(line) + 1
	}
	if len(batch) > 0 || len(batches) == 0 {
		batches = append(batches, batch)
	}
	return batches
}

// truncateLogLine cuts at the frame bound without splitting a UTF-8 rune: a
// half-escaped character would render as U+FFFD in the viewer.
func truncateLogLine(line string) string {
	if len(line) <= logStreamLineMax {
		return line
	}
	cut := logStreamLineMax
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut]
}

// encodeLogLines builds one SSE frame. The id repeats the offset so a client
// that only implements EventSource's Last-Event-ID still resumes correctly.
func encodeLogLines(offset int64, lines []string) ([]byte, error) {
	if lines == nil {
		lines = []string{}
	}
	data, err := json.Marshal(logLinesFrame{Offset: offset, Lines: lines})
	if err != nil {
		return nil, err
	}
	frame := "id: " + strconv.FormatInt(offset, 10) + "\nevent: lines\ndata: " + string(data) + "\n\n"
	return []byte(frame), nil
}

// writeLogFrame writes one frame and flushes it. It also moves the write
// deadline forward: the agent server bounds a JSON answer at 30s, far too short
// for a stream, so each frame renews the deadline instead of disabling it.
func writeLogFrame(w http.ResponseWriter, rc *http.ResponseController, frame []byte) error {
	_ = rc.SetWriteDeadline(time.Now().Add(apiRequestTimeout))
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return rc.Flush()
}
