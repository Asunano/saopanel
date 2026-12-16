package dockerctl

// Streaming container logs: GET /containers/{id}/logs?follow=1.
//
// The daemon sends an 8-byte-framed multiplexed stream (stdout=1, stderr=2)
// for a non-TTY container and raw bytes for a TTY one. This reader decodes the
// frames as they arrive and hands the caller one line at a time; it never
// buffers the response, so a following stream costs one chunk and one bounded
// line per stream. A line longer than logStreamLineMax is truncated instead of
// growing without limit, because a container can print a megabyte without a
// newline.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const (
	logStreamChunk   = 32 << 10
	logStreamLineMax = 4 << 10
)

// The three framing states. They are a separate block so the zero value really
// is "not detected yet": sharing a block with the two sizes would make it 2.
const (
	framingUnknown uint8 = iota
	framingMux
	framingRaw
)

// LogLine is one demultiplexed line. Stream is "stdout" or "stderr"; Text is
// the daemon's line (including its timestamp when timestamps=1). Truncated
// reports that Text is only the head of a longer line.
type LogLine struct {
	Stream    string
	Text      string
	Truncated bool
}

// LogStream is one open follow response. Next returns lines until io.EOF (the
// container exited) or a coded error. Close stops the daemon read.
type LogStream struct {
	body io.ReadCloser
	resp *http.Response
	br   *bufio.Reader

	// framing is 0 until the first bytes tell whether this is a multiplexed
	// (non-TTY) or a raw (TTY) response. Detection is lazy: a quiet container
	// must not hold the HTTP response open waiting for its first 8 bytes.
	framing uint8
	eof     bool
	err     error
	chunk   []byte
	lines   logLineBuffer
}

// LogsStream opens a follow response. tail=0 starts at the current end (no
// history); timestamps prefixes each line; follow=false returns the tail and
// closes. since replays from a daemon timestamp (RFC3339Nano) after a
// reconnect or a pause; with since set, tail=0 omits ?tail= instead of asking
// the daemon for "no history", because the daemon's tail and since filters are
// exclusive: tail=0 would skip the very history since asks for. The caller owns
// the returned stream and must Close it.
func (c *Client) LogsStream(ctx context.Context, id string, tail int,
	timestamps, follow bool, since string) (*LogStream, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return nil, err
	}
	if tail < 0 || tail > maxTail {
		tail = 0
	}
	since = dockerSince(since)
	q := url.Values{
		"stdout":     {"1"},
		"stderr":     {"1"},
		"timestamps": {boolQuery(timestamps)},
		"follow":     {boolQuery(follow)},
	}
	// A cursor replaces the tail window. Sending both is valid Docker, but
	// tail=0 + since would silently drop the replay, so only an explicit
	// positive tail is forwarded alongside a cursor.
	if since == "" || tail > 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	if since != "" {
		q.Set("since", since)
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/logs",
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return nil, err
	}
	return &LogStream{
		body:  resp.Body,
		resp:  resp,
		br:    bufio.NewReaderSize(resp.Body, 64<<10),
		chunk: make([]byte, logStreamChunk),
	}, nil
}

// dockerSince converts the operator-facing cursor into the daemon's form.
// Docker's /logs?since= accepts only a Unix timestamp with an optional
// fractional part; an RFC3339Nano value (what the SSE frame publishes and the
// browser sends back) is rejected with a 400. The conversion keeps the
// nanosecond part, because two log lines can share a second.
func dockerSince(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	return strconv.FormatInt(t.Unix(), 10) + "." + fmt.Sprintf("%09d", t.Nanosecond())
}

// NormalizeStreamTail is the follow endpoint's tail. Zero is legal here and
// means "no history": the client already holds the window it wants and only
// wants what the container writes from now on.
func NormalizeStreamTail(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultTail, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > maxTail {
		return 0, requestInvalid("tail 必须在 0-5000 之间")
	}
	return n, nil
}

// Close releases the daemon response. It is safe to call more than once.
func (s *LogStream) Close() error {
	if s == nil || s.body == nil {
		return nil
	}
	err := s.body.Close()
	s.body = nil
	return err
}

// Next returns the next line. A read error is delivered after any lines that
// were already decoded, and every later call returns the same error.
func (s *LogStream) Next() (LogLine, error) {
	for {
		if line, ok := s.lines.pop(); ok {
			return line, nil
		}
		if s.eof {
			if s.err != nil && s.err != io.EOF {
				return LogLine{}, s.err
			}
			return LogLine{}, io.EOF
		}
		if err := s.readFrame(); err != nil {
			s.eof, s.err = true, err
		}
	}
}

func (s *LogStream) readFrame() error {
	switch s.framing {
	case framingUnknown:
		return s.detectFraming()
	case framingMux:
		var header [8]byte
		if _, err := io.ReadFull(s.br, header[:]); err != nil {
			return s.readEnd(err)
		}
		return s.handleMuxFrame(header[:])
	default:
		return s.readRaw()
	}
}

// detectFraming reads the first eight bytes once. A valid Docker frame header
// means multiplexed; anything else is raw TTY output and is fed as such.
func (s *LogStream) detectFraming() error {
	var head [8]byte
	n, err := io.ReadFull(s.br, head[:])
	if n == 8 && dockerFrameHeader(head[:]) {
		s.framing = framingMux
		return s.handleMuxFrame(head[:])
	}
	s.framing = framingRaw
	if n > 0 {
		s.lines.feed(0, head[:n])
	}
	if err != nil {
		return s.readEnd(err)
	}
	return nil
}

// handleMuxFrame consumes one 8-byte-framed payload. A header that stopped
// looking multiplexed switches the rest of the response to raw rather than
// dropping it.
func (s *LogStream) handleMuxFrame(header []byte) error {
	if !dockerFrameHeader(header) {
		s.framing = framingRaw
		s.lines.feed(0, header)
		return nil
	}
	size := int64(binary.BigEndian.Uint32(header[4:8]))
	if size == 0 {
		return nil
	}
	return s.readPayload(streamIndex(header[0]), size)
}

func (s *LogStream) readPayload(idx int, size int64) error {
	for size > 0 {
		n := int64(len(s.chunk))
		if size < n {
			n = size
		}
		read, err := io.ReadFull(s.br, s.chunk[:n])
		if read > 0 {
			s.lines.feed(idx, s.chunk[:read])
			size -= int64(read)
		}
		if err != nil {
			return s.readEnd(err)
		}
	}
	return nil
}

func (s *LogStream) readRaw() error {
	n, err := s.br.Read(s.chunk)
	if n > 0 {
		s.lines.feed(0, s.chunk[:n])
	}
	if err != nil {
		return s.readEnd(err)
	}
	return nil
}

// readEnd turns EOF shapes into io.EOF after flushing the partial lines. Any
// other error keeps its coded mapping so the HTTP layer can report it.
func (s *LogStream) readEnd(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		s.lines.flush()
		return io.EOF
	}
	return responseReadError(s.resp, err, "读取 Docker 响应失败")
}

func streamIndex(kind byte) int {
	if kind == 2 {
		return 1
	}
	return 0
}

func streamName(idx int) string {
	if idx == 1 {
		return "stderr"
	}
	return "stdout"
}

// logLineBuffer owns the two partial-line buffers. stdout and stderr are kept
// apart so interleaved frames cannot splice half a line from one stream onto
// the other.
type logLineBuffer struct {
	pending []LogLine
	buf     [2][]byte
	over    [2]bool
}

func (b *logLineBuffer) feed(idx int, p []byte) {
	if idx < 0 || idx > 1 {
		idx = 0
	}
	for len(p) > 0 {
		if cut := bytes.IndexByte(p, '\n'); cut >= 0 {
			b.append(idx, p[:cut])
			b.emit(idx, true)
			p = p[cut+1:]
			continue
		}
		b.append(idx, p)
		return
	}
}

func (b *logLineBuffer) append(idx int, p []byte) {
	if len(b.buf[idx]) >= logStreamLineMax {
		b.over[idx] = true
		return
	}
	room := logStreamLineMax - len(b.buf[idx])
	if len(p) > room {
		p = p[:room]
		b.over[idx] = true
	}
	b.buf[idx] = append(b.buf[idx], p...)
}

// emit queues the buffered line. newline marks a line the daemon terminated, so
// an empty one is still output; only the end-of-stream flush skips a buffer
// that never received anything.
func (b *logLineBuffer) emit(idx int, newline bool) {
	if len(b.buf[idx]) == 0 && !b.over[idx] && !newline {
		return
	}
	b.pending = append(b.pending, LogLine{
		Stream: streamName(idx), Text: string(b.buf[idx]), Truncated: b.over[idx],
	})
	b.buf[idx] = b.buf[idx][:0]
	b.over[idx] = false
}

func (b *logLineBuffer) flush() {
	b.emit(0, false)
	b.emit(1, false)
}

func (b *logLineBuffer) pop() (LogLine, bool) {
	if len(b.pending) == 0 {
		return LogLine{}, false
	}
	line := b.pending[0]
	b.pending = b.pending[1:]
	return line, true
}
